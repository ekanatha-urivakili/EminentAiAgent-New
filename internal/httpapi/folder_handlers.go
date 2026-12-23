package httpapi

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/eminentai/eminentai-local/internal/agents"
	"github.com/eminentai/eminentai-local/internal/store"
	"github.com/eminentai/eminentai-local/internal/workspace"
)

// Project folders. The Mac's owner decides twice: WORKSPACE_ROOT is what Docker can see at all, and a
// folder below it is open to agents only after the admin allowed it in the page. Other accounts can not
// allow folders, because the files belong to the owner of the Mac.

const folderCheckTimeout = 3 * time.Second

type folderView struct {
	store.Folder
	Name string `json:"name"`
}

func (s *Server) folderView(f store.Folder) folderView {
	name := path.Base(f.Path)
	if f.Path == "." {
		name = path.Base(s.cfg.WorkspaceRoot)
	}
	if name == "." || name == "/" {
		name = "Workspace"
	}
	return folderView{f, name}
}

// folderAdmin authenticates the admin and checks that there is a runner to hold the files.
func (s *Server) folderAdmin(w http.ResponseWriter, r *http.Request) (store.User, bool) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return u, false
	}
	if !u.IsAdmin {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "only the admin account can open folders of this Mac"})
		return u, false
	}
	if s.folders == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "project folders are not available on this server", "code": "workspace_off"})
		return u, false
	}
	return u, true
}

func (s *Server) writeFolderError(w http.ResponseWriter, err error) {
	var refused *workspace.Error
	switch {
	case errors.As(err, &refused):
		status := refused.Status
		if status != http.StatusForbidden && status != http.StatusNotFound {
			status = http.StatusBadRequest
		}
		msg := refused.Message
		if status == http.StatusNotFound {
			msg = "folder not found"
		}
		writeJSON(w, status, map[string]string{"error": msg})
	case errors.Is(err, workspace.ErrUnavailable):
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error(), "code": "workspace_offline"})
	default:
		s.logger.Error("workspace_request_failed", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "the folder service did not answer, try again", "code": "workspace_offline"})
	}
}

func (s *Server) browse(ctx context.Context, dir string) (workspace.FolderList, error) {
	ctx, cancel := context.WithTimeout(ctx, folderCheckTimeout)
	defer cancel()
	return s.folders.ListFolders(ctx, dir)
}

// handleGetWorkspace says whether agents can reach files, and which folders the caller allowed.
func (s *Server) handleGetWorkspace(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	folders, err := s.db.ListFolders(r.Context(), u.ID, s.cfg.WorkspaceRoot)
	if err != nil {
		s.writeStoreError(w, err, "", "list folders")
		return
	}
	views := make([]folderView, 0, len(folders))
	for _, f := range folders {
		views = append(views, s.folderView(f))
	}
	out := map[string]any{"status": "ready", "detail": "", "root": "", "can_manage": u.IsAdmin, "folders": views}
	if u.IsAdmin {
		out["root"] = s.cfg.WorkspaceRoot
	}
	if s.folders == nil {
		out["status"] = "off"
	} else if _, err := s.browse(r.Context(), "."); err != nil {
		out["status"], out["detail"] = "offline", workspace.ErrUnavailable.Error()
		var refused *workspace.Error
		if errors.As(err, &refused) { // it runs, but the Mac does not let it read
			out["detail"] = refused.Message
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleBrowseWorkspace(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.folderAdmin(w, r); !ok {
		return
	}
	dir := r.URL.Query().Get("path")
	if dir == "" {
		dir = "."
	}
	list, err := s.browse(r.Context(), dir)
	if err != nil {
		s.writeFolderError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func validFolderAccess(w http.ResponseWriter, access string) bool {
	if access == store.FolderRead || access == store.FolderWrite {
		return true
	}
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": "access must be read or write"})
	return false
}

func (s *Server) auditFolder(ctx context.Context, u store.User, action string, id uuid.UUID, access string) {
	s.audit(ctx, store.AuditEvent{UserID: &u.ID, ActorType: "user", Action: action, ResourceType: "workspace_folder", ResourceID: id.String(), PolicyDecision: access})
}

func (s *Server) handleGrantFolder(w http.ResponseWriter, r *http.Request) {
	u, ok := s.folderAdmin(w, r)
	if !ok {
		return
	}
	var req struct {
		Path   string `json:"path"`
		Access string `json:"access"`
	}
	if !decodeBody(w, r, 8<<10, &req) || !validFolderAccess(w, req.Access) {
		return
	}
	if strings.TrimSpace(req.Path) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "choose a folder"})
		return
	}
	// The runner checks that it exists and returns the path without symlinks, so one folder has one name.
	list, err := s.browse(r.Context(), req.Path)
	if err != nil {
		s.writeFolderError(w, err)
		return
	}
	f, err := s.db.GrantFolder(r.Context(), u.ID, s.cfg.WorkspaceRoot, list.Path, req.Access)
	if err != nil {
		s.writeStoreError(w, err, "", "allow folder")
		return
	}
	s.auditFolder(r.Context(), u, "folder.allow", f.ID, f.Access)
	writeJSON(w, http.StatusCreated, map[string]any{"folder": s.folderView(f)})
}

func (s *Server) handlePatchFolder(w http.ResponseWriter, r *http.Request) {
	u, ok := s.folderAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDPath(w, r, "id", "folder")
	if !ok {
		return
	}
	var req struct {
		Access string `json:"access"`
	}
	if !decodeBody(w, r, 1024, &req) || !validFolderAccess(w, req.Access) {
		return
	}
	f, err := s.db.SetFolderAccess(r.Context(), u.ID, s.cfg.WorkspaceRoot, id, req.Access)
	if err != nil {
		s.writeStoreError(w, err, "folder not found", "change folder")
		return
	}
	s.auditFolder(r.Context(), u, "folder.change", f.ID, f.Access)
	writeJSON(w, http.StatusOK, map[string]any{"folder": s.folderView(f)})
}

// handleDeleteFolder works without the runner, so that a permission can always be taken back.
func (s *Server) handleDeleteFolder(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDPath(w, r, "id", "folder")
	if !ok {
		return
	}
	if err := s.db.DeleteFolder(r.Context(), u.ID, id); err != nil {
		s.writeStoreError(w, err, "folder not found", "remove folder")
		return
	}
	s.auditFolder(r.Context(), u, "folder.remove", id, "removed")
	writeJSON(w, http.StatusOK, map[string]string{"status": "removed"})
}

// runFolder finds the files for a new run, and says at once when it could not work.
func (s *Server) runFolder(w http.ResponseWriter, r *http.Request, owner, agentID, folderID string) (string, agents.Workspace, bool) {
	refuse := func(status int, code, msg string) (string, agents.Workspace, bool) {
		writeJSON(w, status, map[string]string{"error": msg, "code": code})
		return "", nil, false
	}
	def, known := agents.Lookup(agentID)
	if !known {
		return refuse(http.StatusBadRequest, "", agents.ErrUnknownAgent.Error())
	}
	dir, name, files := ".", "", agents.Workspace(s.folders)
	if s.db != nil {
		userID, err := uuid.Parse(owner)
		id, idErr := uuid.Parse(folderID)
		if err != nil || idErr != nil {
			return refuse(http.StatusBadRequest, "folder_required", "choose a project folder for the agent first")
		}
		f, err := s.db.GetFolder(r.Context(), userID, s.cfg.WorkspaceRoot, id)
		if err != nil {
			s.writeStoreError(w, err, "folder not found", "load folder")
			return "", nil, false
		}
		dir, name = f.Path, s.folderView(f).Name
		if def.Writes() && f.Access != store.FolderWrite {
			return refuse(http.StatusConflict, "read_only", def.Name+" changes files, and "+name+" is read only")
		}
		files = grantedFolder{db: s.db, runner: s.folders, user: userID, root: s.cfg.WorkspaceRoot, id: id}
	}
	if _, err := s.browse(r.Context(), dir); err != nil {
		s.writeFolderError(w, err)
		return "", nil, false
	}
	return name, files, true
}

// grantedFolder is what a run sees of the Mac. It asks for the permission on every call, so that taking it
// back or making it read only also stops a run that has already started.
type grantedFolder struct {
	db     *store.DB
	runner *workspace.Client
	user   uuid.UUID
	root   string
	id     uuid.UUID
}

func (g grantedFolder) open(ctx context.Context, write bool) (*workspace.Client, error) {
	f, err := g.db.GetFolder(ctx, g.user, g.root, g.id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errors.New("the permission for this folder was taken back")
	}
	if err != nil {
		return nil, errors.New("the permission for this folder could not be checked")
	}
	if write && f.Access != store.FolderWrite {
		return nil, errors.New("this folder is read only")
	}
	return g.runner.In(f.Path), nil
}

func (g grantedFolder) ReadFile(ctx context.Context, path string) (string, bool, error) {
	c, err := g.open(ctx, false)
	if err != nil {
		return "", false, err
	}
	return c.ReadFile(ctx, path)
}

func (g grantedFolder) ListDirectory(ctx context.Context, path string) ([]string, error) {
	c, err := g.open(ctx, false)
	if err != nil {
		return nil, err
	}
	return c.ListDirectory(ctx, path)
}

func (g grantedFolder) SearchFiles(ctx context.Context, path, query string) ([]string, error) {
	c, err := g.open(ctx, false)
	if err != nil {
		return nil, err
	}
	return c.SearchFiles(ctx, path, query)
}

func (g grantedFolder) SearchContent(ctx context.Context, path, query string) ([]string, error) {
	c, err := g.open(ctx, false)
	if err != nil {
		return nil, err
	}
	return c.SearchContent(ctx, path, query)
}

func (g grantedFolder) WriteFile(ctx context.Context, path, content string) error {
	c, err := g.open(ctx, true)
	if err != nil {
		return err
	}
	return c.WriteFile(ctx, path, content)
}
