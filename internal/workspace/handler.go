package workspace

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
)

// maxRequestBytes allows a full-size write after worst-case JSON escaping (6 bytes per byte).
const maxRequestBytes = 6*MaxWriteBytes + 64<<10

type rpcRequest struct {
	Root    string `json:"root,omitempty"` // folder of the workspace that Path is relative to and cannot leave
	Path    string `json:"path"`
	Content string `json:"content,omitempty"`
	Query   string `json:"query,omitempty"`
}

type rpcResponse struct {
	Path      string   `json:"path,omitempty"`
	Content   string   `json:"content,omitempty"`
	Truncated bool     `json:"truncated,omitempty"`
	Entries   []string `json:"entries,omitempty"`
	Error     string   `json:"error,omitempty"`
}

// NewHandler exposes a sandbox over HTTP for the workspace-runner's Unix socket.
func NewHandler(sb *Sandbox) http.Handler {
	mux := http.NewServeMux()
	handle := func(name string, op func(*Sandbox, rpcRequest) (rpcResponse, error)) {
		mux.HandleFunc("POST /v1/"+name, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			var req rpcRequest
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBytes)).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(rpcResponse{Error: "invalid or oversized json"})
				return
			}
			box, err := sb, error(nil)
			if req.Root != "" {
				if box, err = sb.Sub(req.Root); err == nil {
					defer box.Close()
				}
			}
			var resp rpcResponse
			if err == nil {
				resp, err = op(box, req)
			}
			if err != nil {
				w.WriteHeader(statusFor(err))
				resp = rpcResponse{Error: explain(err).Error()}
			}
			_ = json.NewEncoder(w).Encode(resp)
		})
	}
	handle("read_file", func(sb *Sandbox, r rpcRequest) (rpcResponse, error) {
		content, truncated, err := sb.ReadFile(r.Path)
		return rpcResponse{Content: content, Truncated: truncated}, err
	})
	handle("list_directory", func(sb *Sandbox, r rpcRequest) (rpcResponse, error) {
		entries, err := sb.ListDirectory(r.Path)
		return rpcResponse{Entries: entries}, err
	})
	handle("list_folders", func(sb *Sandbox, r rpcRequest) (rpcResponse, error) {
		path, folders, truncated, err := sb.ListFolders(r.Path)
		return rpcResponse{Path: path, Entries: folders, Truncated: truncated}, err
	})
	handle("search_files", func(sb *Sandbox, r rpcRequest) (rpcResponse, error) {
		entries, err := sb.SearchFiles(r.Path, r.Query)
		return rpcResponse{Entries: entries}, err
	})
	handle("search_content", func(sb *Sandbox, r rpcRequest) (rpcResponse, error) {
		entries, err := sb.SearchContent(r.Path, r.Query)
		return rpcResponse{Entries: entries}, err
	})
	handle("write_file", func(sb *Sandbox, r rpcRequest) (rpcResponse, error) {
		return rpcResponse{}, sb.WriteFile(r.Path, []byte(r.Content))
	})
	return mux
}

func statusFor(err error) int {
	switch {
	case errors.Is(err, ErrOutsideWorkspace), errors.Is(err, ErrSensitivePath), errors.Is(err, fs.ErrPermission):
		return http.StatusForbidden
	case errors.Is(err, fs.ErrNotExist):
		return http.StatusNotFound
	case errors.Is(err, ErrTooLarge):
		return http.StatusRequestEntityTooLarge
	default:
		return http.StatusUnprocessableEntity
	}
}
