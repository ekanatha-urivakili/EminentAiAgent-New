// Package legacy imports the chats of the earlier app. host/import.sh reads the old database and sends its rows as
// JSON, one object after the other.
package legacy

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/eminentai/eminentai-local/internal/store"
)

// These are the roles of the old app. It also had system and tool messages, which are not part of a chat here.
const (
	roleUser      = 1
	roleAssistant = 2
)

type message struct {
	ID, Branch, Parent string
	Role               int
	Content            string
	Model              string
	Tokens, Latency    *int
	Created            time.Time
}

type branch struct {
	ID      string
	Created time.Time
	msgs    []message
}

type conversation struct {
	ID, Title string
	Created   time.Time
	branches  []*branch
}

// tree is a conversation in the form of this app: one tree of messages, and the message at which it stands.
type tree struct {
	nodes   []store.ImportedMessage // parents come first
	byOld   map[string]int          // old message id to node
	head    uuid.UUID
	updated time.Time
	skipped int // messages with another role, or without text
}

// build merges the branches of a conversation. The old app copied all earlier messages into every new branch, so equal
// messages after the same parent are one message, and different ones become alternatives.
func (c *conversation) build() tree {
	t := tree{byOld: map[string]int{}, updated: c.Created}
	type place struct {
		parent        uuid.UUID
		role, content string
	}
	known := map[place]int{}
	var headTime time.Time
	slices.SortStableFunc(c.branches, func(a, b *branch) int { return a.Created.Compare(b.Created) }) // the source of a copy comes first
	for _, b := range c.branches {
		slices.SortStableFunc(b.msgs, func(a, b message) int { return a.Created.Compare(b.Created) })
		last := -1
		for _, m := range b.msgs {
			content := strings.ReplaceAll(m.Content, "\x00", "")
			if m.Role != roleUser && m.Role != roleAssistant || strings.TrimSpace(content) == "" {
				t.skipped++
				continue
			}
			node := store.ImportedMessage{Role: "user", Content: content, CreatedAt: m.Created}
			parent := last
			if m.Role == roleAssistant {
				node.Role, node.Model, node.OutputTokens, node.TotalMS = "assistant", m.Model, m.Tokens, m.Latency
				if at, ok := t.byOld[strings.ToLower(m.Parent)]; ok { // another answer to the same question
					parent = at
				}
			}
			var parentID uuid.UUID
			if parent >= 0 {
				parentID = t.nodes[parent].ID
				node.ParentID = &parentID
			}
			key := place{parentID, node.Role, content}
			at, ok := known[key]
			if !ok {
				node.ID = uuid.Must(uuid.NewV7())
				at = len(t.nodes)
				known[key] = at
				t.nodes = append(t.nodes, node)
			}
			t.byOld[strings.ToLower(m.ID)] = at
			last = at
			if !m.Created.Before(headTime) {
				headTime, t.head = m.Created, t.nodes[at].ID
			}
		}
	}
	if headTime.After(t.updated) {
		t.updated = headTime
	}
	return t
}

func (c *conversation) title() string {
	title := []rune(strings.Join(strings.Fields(strings.ReplaceAll(c.Title, "\x00", "")), " "))
	return cmp.Or(string(title[:min(len(title), 200)]), "Imported chat")
}
