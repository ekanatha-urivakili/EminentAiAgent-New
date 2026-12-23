package httpapi

import (
	"net/http"

	"github.com/eminentai/eminentai-local/internal/applog"
)

const activityLimit = 200

// memberEvents are about the app itself and not about a person, so every account may see that they
// happened. Anything not listed here is for the admin only.
var memberEvents = map[string]bool{
	"gateway_starting": true, "postgres_ready_and_migrated": true, "interrupted_generations_recovered": true,
	"ollama_unreachable": true, "model_api_failed": true, "list_models_failed": true, "context_length_failed": true,
	"image_generation_failed": true, "video_generation_failed": true, "image_engine_status_failed": true, "image_engine_stop_failed": true,
	"chat_model_release_failed": true, "transcription_failed": true, "document_read_failed": true,
	"data_key_invalid": true, "generation_save_failed": true, "generation_checkpoint_failed": true,
	"job_search_failed": true, "job_digest_mail_failed": true, "inbox_failed": true,
}

// WithLogs enables the Logs page.
func (s *Server) WithLogs(l *applog.Log) *Server {
	s.logs = l
	return s
}

// handleListLogs returns recent app events and the caller's own activity. An error text can come from
// someone else's request, so only the admin gets the details.
func (s *Server) handleListLogs(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	activity, err := s.db.ListActivity(r.Context(), u.ID, activityLimit)
	if err != nil {
		s.writeStoreError(w, err, "", "list activity")
		return
	}
	out := map[string]any{"admin": u.IsAdmin, "activity": activity, "app": []applog.Entry{}}
	if s.logs != nil {
		entries := []applog.Entry{}
		for _, e := range s.logs.Recent() {
			if !u.IsAdmin {
				if !memberEvents[e.Event] {
					continue
				}
				e.Detail = ""
			}
			entries = append(entries, e)
		}
		out["app"], out["since"] = entries, s.logs.Started()
	}
	writeJSON(w, http.StatusOK, out)
}
