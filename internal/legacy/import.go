package legacy

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/eminentai/eminentai-local/internal/docs"
	"github.com/eminentai/eminentai-local/internal/store"
)

const (
	maxImage = 20 << 20 // larger than an upload in the app may be: these exist already
	maxText  = 1 << 20
	// the same mark that a document gets when it is attached in the app
	cutMark = "\n\n[The document continues. Only the beginning was read.]"
)

var (
	imageTypes = []string{"image/png", "image/jpeg", "image/webp", "image/gif"}
	oldImage   = regexp.MustCompile(`/api/generated-images/([A-Za-z0-9._-]+)`)
)

// Documents reads PDF and Word files. Only the doc-runner may parse them.
type Documents interface {
	Extract(ctx context.Context, raw []byte) (docs.Result, error)
}

// Report says what an import did, or would do. It never holds text of a chat.
type Report struct {
	Conversations, Messages, Images, Documents int
	Already                                    int // conversations of an earlier import
	Empty                                      int // conversations without a message
	SkippedMessages                            int
	MissingImages                              int // named in a chat, but not in the folder with the images
	Problems                                   []string
}

func (r Report) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Chats:      %d\nMessages:   %d\nPictures:   %d\nDocuments:  %d\n", r.Conversations, r.Messages, r.Images, r.Documents)
	line := func(n int, text string) {
		if n > 0 {
			fmt.Fprintf(&b, "%s: %d\n", text, n)
		}
	}
	line(r.Already, "Chats that an earlier import brought, left alone")
	line(r.Empty, "Chats without messages, left out")
	line(r.SkippedMessages, "System, tool and empty messages, left out")
	line(r.MissingImages, "Pictures that a chat names and the folder with the pictures does not have")
	for _, p := range r.Problems {
		b.WriteString("Problem: " + p + "\n")
	}
	return b.String()
}

type row struct {
	T            string `json:"t"`
	ID           string `json:"id"`
	Conversation string `json:"conversation"`
	Branch       string `json:"branch"`
	Message      string `json:"message"`
	Parent       string `json:"parent"`
	Title        string `json:"title"`
	Name         string `json:"name"`
	Role         int    `json:"role"`
	Content      string `json:"content"`
	Model        string `json:"model"`
	Tokens       *int   `json:"tokens"`
	Latency      *int   `json:"latency"`
	Created      string `json:"created"`
	Data         string `json:"data"` // base64
}

// when reads a time as Entity Framework writes it into SQLite: in UTC, without saying so.
func when(s string) time.Time {
	for _, layout := range []string{"2006-01-02 15:04:05.9999999", "2006-01-02T15:04:05.9999999", time.RFC3339Nano} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

type importer struct {
	db     *store.DB
	docs   Documents
	user   uuid.UUID
	apply  bool
	report Report

	convs    map[string]*conversation
	order    []*conversation
	branches map[string]*branch
	owner    map[string]string // message to conversation
	done     map[string]bool   // conversations of an earlier import
	wanted   map[string]bool   // names of old pictures that a chat shows

	pictures map[string]uuid.UUID               // old picture name to upload
	images   map[string][]string                // message to the links of its attached images
	files    map[string][]store.ImportedFileRef // message to its documents
}

// Import reads the rows and stores them for a user. Without apply it only counts. The text of the chats is kept in
// memory until the end, but attachments are stored one by one, because they can be large.
func Import(ctx context.Context, db *store.DB, reader Documents, userID uuid.UUID, in io.Reader, apply bool) (Report, error) {
	im := &importer{
		db: db, docs: reader, user: userID, apply: apply, convs: map[string]*conversation{}, branches: map[string]*branch{}, owner: map[string]string{},
		wanted: map[string]bool{}, pictures: map[string]uuid.UUID{}, images: map[string][]string{}, files: map[string][]store.ImportedFileRef{},
	}
	var err error
	if im.done, err = db.ImportedConversations(ctx, userID); err != nil {
		return im.report, err
	}
	dec, complete := json.NewDecoder(in), false
	for n := 1; !complete; n++ {
		var r row
		if err := dec.Decode(&r); errors.Is(err, io.EOF) {
			return im.report, errors.New("the data ends too early: nothing more was imported")
		} else if err != nil {
			return im.report, fmt.Errorf("row %d of the data cannot be read", n) // without the cause, which can quote the chat
		}
		if complete, err = im.take(ctx, r); err != nil {
			return im.report, err
		}
	}
	for name := range im.wanted {
		if _, ok := im.pictures[name]; !ok {
			im.report.MissingImages++
		}
	}
	for _, c := range im.order {
		if err := im.save(ctx, c); err != nil {
			return im.report, err
		}
	}
	return im.report, nil
}

func (im *importer) take(ctx context.Context, r row) (complete bool, err error) {
	id := strings.ToLower(r.ID)
	switch r.T {
	case "conversation":
		if im.done[id] {
			im.report.Already++
			return false, nil
		}
		c := &conversation{ID: id, Title: r.Title, Created: when(r.Created)}
		im.convs[id] = c
		im.order = append(im.order, c)
	case "branch":
		if c := im.convs[strings.ToLower(r.Conversation)]; c != nil {
			b := &branch{ID: id, Created: when(r.Created)}
			c.branches = append(c.branches, b)
			im.branches[id], im.owner[id] = b, c.ID
		}
	case "message":
		if b := im.branches[strings.ToLower(r.Branch)]; b != nil {
			b.msgs = append(b.msgs, message{ID: id, Parent: r.Parent, Role: r.Role, Content: r.Content, Model: r.Model, Tokens: r.Tokens, Latency: r.Latency, Created: when(r.Created)})
			im.owner[id] = im.owner[b.ID]
			for _, m := range oldImage.FindAllStringSubmatch(r.Content, -1) {
				im.wanted[m[1]] = true
			}
		}
	case "attachment":
		if msg := strings.ToLower(r.Message); im.owner[msg] != "" {
			return false, im.attachment(ctx, r, id, msg)
		}
	case "picture":
		if !im.wanted[r.Name] {
			return false, nil
		}
		raw, err := base64.StdEncoding.DecodeString(r.Data)
		if err != nil || !isImage(raw) {
			im.problem("the picture %s cannot be used", r.Name)
			return false, nil
		}
		im.pictures[r.Name], err = im.image(ctx, r.Name, raw)
		return false, err
	case "end":
		return true, nil
	default:
		return false, errors.New("the data has a part that this version does not know")
	}
	return false, nil
}

func (im *importer) problem(format string, args ...any) {
	if len(im.report.Problems) < 50 {
		im.report.Problems = append(im.report.Problems, fmt.Sprintf(format, args...))
	}
}

func isImage(raw []byte) bool {
	return len(raw) > 0 && len(raw) <= maxImage && slices.Contains(imageTypes, http.DetectContentType(raw))
}

func (im *importer) image(ctx context.Context, legacyID string, raw []byte) (uuid.UUID, error) {
	im.report.Images++
	if !im.apply {
		return uuid.Nil, nil
	}
	return im.db.ImportUpload(ctx, im.user, legacyID, http.DetectContentType(raw), raw)
}

// cleanName keeps a file name from breaking the Markdown or the prompt that it is written into.
func cleanName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || strings.ContainsRune("[]()<>\\", r) {
			return -1
		}
		return r
	}, filepath.Base(strings.ReplaceAll(name, "\\", "/")))
	if r := []rune(strings.TrimSpace(name)); len(r) > 0 && string(r) != "." {
		return string(r[:min(len(r), 120)])
	}
	return "file"
}

func (im *importer) attachment(ctx context.Context, r row, id, msg string) error {
	name := cleanName(r.Name)
	data := r.Data
	if _, after, ok := strings.Cut(data, ";base64,"); ok {
		data = after
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(raw) == 0 {
		im.problem("the attachment %s is damaged", name)
		return nil
	}
	if isImage(raw) {
		upload, err := im.image(ctx, id, raw)
		im.images[msg] = append(im.images[msg], "!["+name+"](/api/uploads/"+upload.String()+")")
		return err
	}
	if !im.apply {
		im.report.Documents++
		return nil
	}
	mediaType, text, err := im.read(ctx, raw)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		im.problem("the attachment %s was left out: %s", name, err)
		return nil
	}
	im.report.Documents++
	file, err := im.db.ImportFile(ctx, im.user, id, name, mediaType, text)
	im.files[msg] = append(im.files[msg], store.ImportedFileRef{FileID: file})
	return err
}

func (im *importer) read(ctx context.Context, raw []byte) (mediaType, text string, err error) {
	if mediaType, err = docs.Kind(raw); err != nil {
		return "", "", err
	}
	cut := false
	if mediaType == "" {
		if !utf8.Valid(raw) || slices.Contains(raw, 0) {
			return "", "", docs.ErrUnsupported
		}
		mediaType, text = "text/plain", strings.TrimPrefix(string(raw), "\ufeff")
	} else {
		if im.docs == nil {
			return "", "", docs.ErrUnavailable
		}
		res, err := im.docs.Extract(ctx, raw)
		if err != nil {
			return "", "", err
		}
		text, cut = res.Text, res.Truncated
	}
	if len(text) > maxText {
		text, cut = strings.ToValidUTF8(text[:maxText], ""), true
	}
	if cut {
		text += cutMark
	}
	return mediaType, text, nil
}

func (im *importer) save(ctx context.Context, c *conversation) error {
	// Links and documents are added before the branches are merged, on the copy that has them.
	t := c.build()
	im.report.SkippedMessages += t.skipped
	if len(t.nodes) == 0 {
		im.report.Empty++
		return nil
	}
	for _, b := range c.branches { // attachments were not copied into new branches, but their message was
		for _, m := range b.msgs {
			at, ok := t.byOld[m.ID]
			if !ok {
				continue
			}
			for _, link := range im.images[m.ID] {
				t.nodes[at].Content += "\n\n" + link
			}
			t.nodes[at].Files = append(t.nodes[at].Files, im.files[m.ID]...)
		}
	}
	for i := range t.nodes {
		t.nodes[i].Content = oldImage.ReplaceAllStringFunc(t.nodes[i].Content, func(link string) string {
			if id, ok := im.pictures[oldImage.FindStringSubmatch(link)[1]]; ok {
				return "/api/uploads/" + id.String()
			}
			return link
		})
	}
	im.report.Conversations++
	im.report.Messages += len(t.nodes)
	if !im.apply {
		return nil
	}
	return im.db.ImportConversation(ctx, im.user, store.ImportedConversation{
		LegacyID: c.ID, Title: c.title(), CreatedAt: c.Created, UpdatedAt: t.updated, Messages: t.nodes, Head: t.head,
	})
}
