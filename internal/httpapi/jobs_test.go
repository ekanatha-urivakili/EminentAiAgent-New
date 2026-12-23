package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/chat"
	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/crypto"
	"github.com/eminentai/eminentai-local/internal/jobrunner"
	"github.com/eminentai/eminentai-local/internal/jobs"
	"github.com/eminentai/eminentai-local/internal/redisx"
	"github.com/eminentai/eminentai-local/internal/store"
)

// fakeBoard answers like Reed.
type fakeBoard struct {
	mu   sync.Mutex
	keys []string
	list []jobs.Posting
	err  error
	wait chan struct{}
}

func (f *fakeBoard) Find(_ context.Context, key string, _ jobs.Search) ([]jobs.Posting, error) {
	if f.wait != nil {
		<-f.wait
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys = append(f.keys, key)
	return f.list, f.err
}

func (f *fakeBoard) set(err error, list ...jobs.Posting) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list, f.err = list, err
}

func (f *fakeBoard) calls() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.keys) }

type fakePost struct {
	mu   sync.Mutex
	sent []string
	err  error
}

func (f *fakePost) SendText(_ context.Context, to, subject, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, to+"\n"+subject+"\n"+text)
	return f.err
}

func reedJob(id, title string) jobs.Posting {
	now := time.Now()
	return jobs.Posting{Source: "reed", ExternalID: id, Title: title, Company: "Acme " + id, Location: "Leeds", SalaryMin: 70000, SalaryMax: 80000,
		URL: "https://www.reed.co.uk/jobs/" + id, Description: "Kubernetes, Golang and PostgreSQL.", Posted: &now}
}

func newJobServer(t *testing.T) (*client, *fakeBoard, *fakePost, *jobrunner.Runner, *store.DB, string) {
	t.Helper()
	db, board, post := openTestDB(t), &fakeBoard{}, &fakePost{}
	vault, err := crypto.NewVault([]byte("a data key for tests, long enough"))
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctrl, model := admission.NewController(8), &fakeModel{}
	mgr := chat.NewManager(model, ctrl, time.Minute, 128)
	runner := jobrunner.New(db, board, vault, post, "http://localhost/app/jobs", log)
	ts := httptest.NewServer(NewServer(config.Load(), log, mgr, ctrl, model).WithPersistence(db, redisx.New("", ""), nil).WithVault(vault).WithJobs(runner))
	t.Cleanup(func() { // before the database closes
		mgr.Shutdown()
		_ = mgr.Drain(context.Background())
		ts.Close()
	})
	return register(t, ts.URL, "alice@x.io"), board, post, runner, db, ts.URL
}

func jobSettings(schedule obj) obj {
	return obj{"mail_digest": true, "schedule": schedule, "search": obj{
		"titles": []string{"Go engineer"}, "skills": []string{"Golang", "Kubernetes"}, "excluded": []string{"gambling"}, "location": "Leeds", "radius_miles": 20,
		"posted_within_days": 7, "employment_types": []string{}, "work_modes": []string{}, "min_salary": 0, "min_day_rate": 0, "min_contract_months": 0,
	}}
}

var off = obj{"enabled": false, "time": "10:00", "time_zone": "Europe/London"}

func (c *client) must(method, path string, body any) obj {
	c.t.Helper()
	code, out := c.do(method, path, body)
	if code != http.StatusOK {
		c.t.Fatalf("%s %s: %d %v", method, path, code, out)
	}
	return out
}

func TestJobs_SearchByHand(t *testing.T) {
	alice, board, post, _, db, url := newJobServer(t)
	if code, out := alice.do("POST", "/api/jobs/runs", obj{}); code != http.StatusConflict || !strings.Contains(out["error"].(string), "Reed key") {
		t.Errorf("a search without a source: %d %v", code, out)
	}
	alice.must("PUT", "/api/jobs/reed-key", obj{"key": " secret-key "})
	if code, out := alice.do("POST", "/api/jobs/runs", obj{}); code != http.StatusConflict || !strings.Contains(out["error"].(string), "job title") {
		t.Errorf("a search for nothing: %d %v", code, out)
	}
	if runs := alice.must("GET", "/api/jobs", nil)["runs"].([]any); len(runs) != 0 {
		t.Errorf("a search that could not start is in the list: %v", runs)
	}
	alice.must("PUT", "/api/jobs/settings", jobSettings(off))
	var stored []byte
	if err := db.Pool.QueryRow(context.Background(), `SELECT key_cipher FROM job_profiles`).Scan(&stored); err != nil || bytes.Contains(stored, []byte("secret-key")) {
		t.Errorf("the key is not encrypted: %v", err)
	}
	if code, _ := alice.do("PUT", "/api/jobs/cv", obj{"name": "cv.txt", "data": base64.StdEncoding.EncodeToString([]byte("Golang engineer"))}); code != http.StatusOK {
		t.Errorf("cv: %d", code)
	}

	board.set(nil, reedJob("1", "Senior Go engineer"), reedJob("2", "Go engineer"), reedJob("3", "Baker"))
	run := alice.must("POST", "/api/jobs/runs", obj{})
	if run["status"] != "done" || run["matched"] != 2.0 || run["fresh"] != 2.0 || run["mail"] != "none" || board.keys[0] != "secret-key" {
		t.Fatalf("got %v, keys %v", run, board.keys)
	}
	id := run["id"].(string)
	got := alice.must("GET", "/api/jobs/runs/"+id, nil)
	results := got["results"].([]any)
	first := results[0].(obj)
	if len(results) != 2 || first["is_new"] != true || first["recommended"] != true || first["posting"].(obj)["url"] == "" {
		t.Fatalf("got %v", results)
	}
	if got["run"].(obj)["rejected"].(obj)["another job title"] != 1.0 {
		t.Errorf("got %v", got["run"])
	}

	// A job that was hidden stays away, and the other one is not new any more.
	alice.must("PATCH", "/api/jobs/listings/"+first["id"].(string), obj{"state": "hidden"})
	if run = alice.must("POST", "/api/jobs/runs", obj{}); run["matched"] != 1.0 || run["fresh"] != 0.0 {
		t.Errorf("got %v", run)
	}
	page := alice.must("GET", "/api/jobs", nil)
	if page["has_key"] != true || page["cv"].(obj)["name"] != "cv.txt" || len(page["runs"].([]any)) != 2 || page["next_run"] != nil {
		t.Errorf("got %v", page)
	}
	if len(post.sent) != 0 {
		t.Error("a search by hand sent a mail")
	}

	// Another account sees none of it.
	bob := register(t, url, "bob@x.io")
	for _, path := range []string{"/api/jobs/runs/" + id, "/api/jobs/runs/" + id + "/report"} {
		if code, _ := bob.do("GET", path, nil); code != http.StatusNotFound {
			t.Errorf("%s for another account: %d", path, code)
		}
	}
	if code, _ := bob.do("PATCH", "/api/jobs/listings/"+first["id"].(string), obj{"state": "saved"}); code != http.StatusNotFound {
		t.Errorf("another account changed a job: %d", code)
	}
	if page := bob.must("GET", "/api/jobs", nil); page["has_key"] != false || page["cv"] != nil || len(page["runs"].([]any)) != 0 {
		t.Errorf("got %v", page)
	}

	// Without the key only imported jobs are left.
	alice.must("DELETE", "/api/jobs/reed-key", nil)
	out := alice.must("POST", "/api/jobs/import", obj{"jobs": []obj{{"title": "Go engineer", "company": "Import Ltd"}, {"title": "no company"}}})
	if out["imported"] != 1.0 || out["skipped"] != 1.0 {
		t.Errorf("got %v", out)
	}
	if run = alice.must("POST", "/api/jobs/runs", obj{}); run["matched"] != 1.0 || run["fresh"] != 1.0 {
		t.Errorf("got %v", run)
	}
}

func TestJobs_BadInput(t *testing.T) {
	alice, board, _, _, _, _ := newJobServer(t)
	wrong := jobSettings(obj{"enabled": true, "time": "25:00", "time_zone": "Europe/London"})
	if code, _ := alice.do("PUT", "/api/jobs/settings", wrong); code != http.StatusBadRequest {
		t.Errorf("a time that does not exist: %d", code)
	}
	if code, _ := alice.do("PUT", "/api/jobs/reed-key", obj{"key": "two words"}); code != http.StatusBadRequest {
		t.Errorf("key: %d", code)
	}
	if code, _ := alice.do("POST", "/api/jobs/import", obj{"jobs": []obj{}}); code != http.StatusBadRequest {
		t.Errorf("empty import: %d", code)
	}
	// A key that Reed refuses is a result, not a failure of the app, and the page says what to do.
	alice.must("PUT", "/api/jobs/settings", jobSettings(off))
	alice.must("PUT", "/api/jobs/reed-key", obj{"key": "k"})
	board.set(jobs.ErrKey)
	run := alice.must("POST", "/api/jobs/runs", obj{})
	if source := run["sources"].([]any)[0].(obj); run["status"] != "failed" || !strings.Contains(source["note"].(string), "key") {
		t.Errorf("got %v", run)
	}
}

func TestJobs_OneAtATime(t *testing.T) {
	alice, board, _, _, _, _ := newJobServer(t)
	alice.must("PUT", "/api/jobs/settings", jobSettings(off))
	alice.must("PUT", "/api/jobs/reed-key", obj{"key": "k"})
	board.wait = make(chan struct{})
	first := make(chan int)
	go func() { code, _ := alice.do("POST", "/api/jobs/runs", obj{}); first <- code }()
	for deadline := time.Now().Add(5 * time.Second); len(alice.must("GET", "/api/jobs", nil)["runs"].([]any)) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the first search never started")
		}
	}
	if code, _ := alice.do("POST", "/api/jobs/runs", obj{}); code != http.StatusConflict {
		t.Errorf("a second search at the same time: %d", code)
	}
	close(board.wait)
	if code := <-first; code != http.StatusOK {
		t.Errorf("first search: %d", code)
	}
}

// everyDay plans a run that was due a moment ago, and pretends that the schedule is older.
func everyDay(t *testing.T, c *client, db *store.DB) {
	t.Helper()
	due := time.Now().UTC().Add(-time.Minute)
	c.must("PUT", "/api/jobs/settings", jobSettings(obj{"enabled": true, "time": due.Format("15:04"), "time_zone": "UTC"}))
	if _, err := db.Pool.Exec(context.Background(), `UPDATE job_profiles SET scheduled_since = now() - interval '50 hours'`); err != nil {
		t.Fatal(err)
	}
}

func TestJobs_PlannedSearchRunsOnceADay(t *testing.T) {
	alice, board, post, runner, db, _ := newJobServer(t)
	alice.must("PUT", "/api/jobs/reed-key", obj{"key": "k"})
	board.set(nil, reedJob("1", "Go engineer"))
	alice.must("PUT", "/api/jobs/settings", jobSettings(obj{"enabled": true, "time": time.Now().UTC().Add(-time.Minute).Format("15:04"), "time_zone": "UTC"}))
	runner.Tick(context.Background())
	if board.calls() != 0 {
		t.Fatal("a new schedule caught up on a time before it was made")
	}

	everyDay(t, alice, db)
	var wg sync.WaitGroup
	for range 3 { // as after a restart, or with two gateways
		wg.Go(func() { runner.Tick(context.Background()) })
	}
	wg.Wait()
	runner.Tick(context.Background())
	if board.calls() != 1 || len(post.sent) != 1 {
		t.Fatalf("%d searches and %d mails for one day", board.calls(), len(post.sent))
	}
	if m := post.sent[0]; !strings.HasPrefix(m, "alice@x.io\n1 new job fits you\n") || !strings.Contains(m, "Go engineer, Acme 1") {
		t.Errorf("got %q", m)
	}
	runs := alice.must("GET", "/api/jobs", nil)["runs"].([]any)
	if len(runs) != 3 || runs[0].(obj)["mail"] != "sent" || runs[1].(obj)["status"] != "skipped" {
		t.Errorf("got %v", runs)
	}
	notes := alice.must("GET", "/api/notifications", nil)["notifications"].([]any)
	if len(notes) != 1 || notes[0].(obj)["resource_type"] != "jobs" || notes[0].(obj)["title"] != "1 new job fits you" {
		t.Errorf("got %v", notes)
	}
}

func TestJobs_PlannedSearchTriesAgain(t *testing.T) {
	alice, board, post, runner, db, _ := newJobServer(t)
	ctx := context.Background()
	alice.must("PUT", "/api/jobs/reed-key", obj{"key": "k"})
	board.set(errors.New("Reed could not be reached"))
	everyDay(t, alice, db)
	now := func() {
		t.Helper()
		if _, err := db.Pool.Exec(ctx, `UPDATE work_items SET next_attempt_at = now() WHERE status = 'pending'`); err != nil {
			t.Fatal(err)
		}
	}
	runner.Tick(ctx)
	runner.Tick(ctx) // too early
	if board.calls() != 1 {
		t.Fatalf("%d tries without a pause", board.calls())
	}
	now()
	board.set(nil, reedJob("1", "Go engineer"))
	runner.Tick(ctx)
	run := alice.must("GET", "/api/jobs", nil)["runs"].([]any)[0].(obj)
	if run["status"] != "done" || run["fresh"] != 1.0 || len(post.sent) != 1 {
		t.Errorf("got %v, %d mails", run, len(post.sent))
	}
}

// A crash after the search and before the mail must neither search again nor lose the mail, and one while sending
// must not send it twice.
func TestJobs_MailAfterACrash(t *testing.T) {
	alice, board, post, runner, db, _ := newJobServer(t)
	ctx := context.Background()
	alice.must("PUT", "/api/jobs/reed-key", obj{"key": "k"})
	board.set(nil, reedJob("1", "Go engineer"))
	everyDay(t, alice, db)
	runner.Tick(ctx)
	again := func(mail string) {
		t.Helper()
		if _, err := db.Pool.Exec(ctx, `UPDATE job_runs SET mail_status = $1 WHERE status = 'done'`, mail); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Pool.Exec(ctx, `UPDATE work_items SET status = 'leased', lease_expires_at = now()`); err != nil {
			t.Fatal(err)
		}
		runner.Tick(ctx)
	}
	again("pending")
	if board.calls() != 1 || len(post.sent) != 2 || post.sent[0] != post.sent[1] {
		t.Fatalf("%d searches, mails %q", board.calls(), post.sent)
	}
	again("sending")
	if len(post.sent) != 2 {
		t.Error("a mail that may have been sent was sent again")
	}
}

func TestJobs_KeyIsBoundToTheAccount(t *testing.T) {
	alice, board, _, runner, db, url := newJobServer(t)
	alice.must("PUT", "/api/jobs/reed-key", obj{"key": "k"})
	bob := register(t, url, "bob@x.io")
	bob.must("PUT", "/api/jobs/settings", jobSettings(off))
	if _, err := db.Pool.Exec(context.Background(), `UPDATE job_profiles b SET key_nonce = a.key_nonce, key_cipher = a.key_cipher FROM job_profiles a WHERE a.key_cipher IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	var id uuid.UUID
	if err := db.Pool.QueryRow(context.Background(), `SELECT id FROM users WHERE email = 'bob@x.io'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	run, err := runner.Run(context.Background(), id)
	if err != nil || run.Status != "failed" || board.calls() != 0 {
		t.Errorf("a copied key worked: %v %v", run, err)
	}
}
