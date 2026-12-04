package shortener

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func testHandler(t *testing.T, store *Store) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	store.Register(mux)
	return mux
}

func request(t *testing.T, handler http.Handler, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(method, target, strings.NewReader(body)))
	return recorder
}

func TestLinkLifecycleAndPersistence(t *testing.T) {
	path := t.TempDir() + "/links.json"
	store, err := Open(path)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	handler := testHandler(t, store)

	invalid := request(t, handler, http.MethodPost, "/links", `{"url":"ftp://example.org"}`)
	if invalid.Code != http.StatusBadRequest || !strings.Contains(invalid.Body.String(), `"error":"validation"`) || !strings.Contains(invalid.Body.String(), "http or https") {
		t.Fatalf("invalid URL response = (%d, %s)", invalid.Code, invalid.Body.String())
	}

	badCode := request(t, handler, http.MethodPost, "/links", `{"url":"https://example.org","code":"bad"}`)
	if badCode.Code != http.StatusBadRequest || !strings.Contains(badCode.Body.String(), `"error":"validation"`) {
		t.Fatalf("invalid custom code response = (%d, %s)", badCode.Code, badCode.Body.String())
	}

	created := request(t, handler, http.MethodPost, "/links", `{"url":"https://example.org/path","code":"sample"}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201: %s", created.Code, created.Body.String())
	}
	var link Link
	if err := json.Unmarshal(created.Body.Bytes(), &link); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if link.ID != 1 || link.Code != "sample" || link.URL != "https://example.org/path" || link.CreatedAt.IsZero() {
		t.Fatalf("unexpected create response: %+v", link)
	}
	newer := request(t, handler, http.MethodPost, "/links", `{"url":"https://example.net","code":"newer"}`)
	if newer.Code != http.StatusCreated {
		t.Fatalf("create second link status = %d, want 201", newer.Code)
	}
	listed := request(t, handler, http.MethodGet, "/links", "")
	var ordered []Link
	if err := json.Unmarshal(listed.Body.Bytes(), &ordered); err != nil {
		t.Fatalf("decode link list: %v", err)
	}
	if listed.Code != http.StatusOK || len(ordered) != 2 || ordered[0].Code != "newer" {
		t.Fatalf("link list order = (%d, %+v), want newest first", listed.Code, ordered)
	}

	beforeVisit := request(t, handler, http.MethodGet, "/links/sample/stats", "")
	var stats struct {
		Code      string  `json:"code"`
		Visits    int     `json:"visits"`
		LastVisit *string `json:"last_visit_at"`
	}
	if err := json.Unmarshal(beforeVisit.Body.Bytes(), &stats); err != nil {
		t.Fatalf("decode initial stats: %v", err)
	}
	if beforeVisit.Code != http.StatusOK || stats.Code != "sample" || stats.Visits != 0 || stats.LastVisit != nil {
		t.Fatalf("initial stats = (%d, %+v), want visits 0 and null last_visit_at", beforeVisit.Code, stats)
	}

	redirect := request(t, handler, http.MethodGet, "/sample", "")
	if redirect.Code != http.StatusFound || redirect.Header().Get("Location") != "https://example.org/path" {
		t.Fatalf("redirect = (%d, %q), want 302 to original URL", redirect.Code, redirect.Header().Get("Location"))
	}
	for i := 0; i < 2; i++ {
		response := request(t, handler, http.MethodGet, "/links/sample/stats", "")
		if err := json.Unmarshal(response.Body.Bytes(), &stats); err != nil {
			t.Fatalf("decode stats: %v", err)
		}
		if response.Code != http.StatusOK || stats.Visits != 1 || stats.LastVisit == nil {
			t.Fatalf("stats read %d = (%d, %+v), want 1 visit and timestamp", i+1, response.Code, stats)
		}
	}

	// Opening a new Store simulates a process restart and must retain links and analytics.
	restarted, err := Open(path)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	restartedHandler := testHandler(t, restarted)
	afterRestart := request(t, restartedHandler, http.MethodGet, "/links/sample/stats", "")
	if err := json.Unmarshal(afterRestart.Body.Bytes(), &stats); err != nil {
		t.Fatalf("decode stats after restart: %v", err)
	}
	if afterRestart.Code != http.StatusOK || stats.Visits != 1 || stats.LastVisit == nil {
		t.Fatalf("stats after restart = (%d, %+v), want persisted visit", afterRestart.Code, stats)
	}
	restartedRedirect := request(t, restartedHandler, http.MethodGet, "/sample", "")
	if restartedRedirect.Code != http.StatusFound || restartedRedirect.Header().Get("Location") != "https://example.org/path" {
		t.Fatalf("redirect after restart = (%d, %q)", restartedRedirect.Code, restartedRedirect.Header().Get("Location"))
	}

	removed := request(t, restartedHandler, http.MethodDelete, "/links/sample", "")
	if removed.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", removed.Code)
	}
	missing := request(t, restartedHandler, http.MethodGet, "/sample", "")
	if missing.Code != http.StatusNotFound || !strings.Contains(missing.Body.String(), `"error":"not_found"`) {
		t.Fatalf("unknown-code response = (%d, %s), want 404 not_found", missing.Code, missing.Body.String())
	}
	missingDelete := request(t, restartedHandler, http.MethodDelete, "/links/sample", "")
	if missingDelete.Code != http.StatusNotFound {
		t.Fatalf("delete missing status = %d, want 404", missingDelete.Code)
	}
}

func TestListOrdersEqualCreationTimesByAscendingID(t *testing.T) {
	createdAt := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	store := New()
	store.links["second"] = Link{ID: 2, Code: "second", CreatedAt: createdAt}
	store.links["first"] = Link{ID: 1, Code: "first", CreatedAt: createdAt}

	response := request(t, testHandler(t, store), http.MethodGet, "/links", "")
	if response.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200", response.Code)
	}
	var links []Link
	if err := json.Unmarshal(response.Body.Bytes(), &links); err != nil {
		t.Fatalf("decode link list: %v", err)
	}
	if len(links) != 2 || links[0].ID != 1 || links[1].ID != 2 {
		t.Fatalf("link list = %+v, want IDs 1 then 2", links)
	}
}

func TestCreateRejectsInvalidRequestBody(t *testing.T) {
	handler := testHandler(t, New())
	tests := []struct {
		name string
		body string
	}{
		{"empty code", `{"url":"https://example.org","code":""}`},
		{"null code", `{"url":"https://example.org","code":null}`},
		{"numeric code", `{"url":"https://example.org","code":1234}`},
		{"malformed JSON", `{"url":"https://example.org"`},
		{"extra JSON value", `{"url":"https://example.org"} {}`},
		{"trailing garbage", `{"url":"https://example.org"} !`},
		{"body exceeds size limit", `{"url":"https://example.org"}` + strings.Repeat(" ", 1<<20)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := request(t, handler, http.MethodPost, "/links", tt.body)
			if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), `"error":"validation"`) {
				t.Fatalf("create response = (%d, %s), want 400 validation", response.Code, response.Body.String())
			}
		})
	}
}

func TestGeneratedCodeHasRequiredLength(t *testing.T) {
	handler := testHandler(t, New())
	response := request(t, handler, http.MethodPost, "/links", `{"url":"https://example.org"}`)
	if response.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201: %s", response.Code, response.Body.String())
	}
	var link Link
	if err := json.Unmarshal(response.Body.Bytes(), &link); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if len(link.Code) != 7 || !validCode(link.Code) {
		t.Fatalf("generated code = %q, want 7 valid code characters", link.Code)
	}
}

func TestSimultaneousCustomCodeRequestsDoNotDuplicate(t *testing.T) {
	store, err := Open(t.TempDir() + "/links.json")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	handler := testHandler(t, store)
	const requests = 16
	type result struct {
		status int
		body   string
	}
	statuses := make(chan result, requests)
	var wg sync.WaitGroup
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/links", strings.NewReader(`{"url":"https://example.org","code":"shared"}`)))
			statuses <- result{status: response.Code, body: response.Body.String()}
		}()
	}
	wg.Wait()
	close(statuses)
	created, conflict := 0, 0
	for response := range statuses {
		switch response.status {
		case http.StatusCreated:
			created++
		case http.StatusConflict:
			conflict++
			if !strings.Contains(response.body, `"error":"conflict"`) {
				t.Errorf("409 response has wrong error body: %s", response.body)
			}
		default:
			t.Errorf("simultaneous create returned unexpected status %d: %s", response.status, response.body)
		}
	}
	if created != 1 || conflict != requests-1 {
		t.Fatalf("got %d creates and %d conflicts; want 1 create and %d conflicts", created, conflict, requests-1)
	}
	list := request(t, handler, http.MethodGet, "/links", "")
	var links []Link
	if err := json.Unmarshal(list.Body.Bytes(), &links); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if list.Code != http.StatusOK || len(links) != 1 || links[0].Code != "shared" {
		t.Fatalf("list after simultaneous requests = (%d, %+v), want one shared code", list.Code, links)
	}
}

func TestResetPersistsEmptyStore(t *testing.T) {
	path := t.TempDir() + "/links.json"
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if response := request(t, testHandler(t, store), http.MethodPost, "/links", `{"url":"https://example.org","code":"keep"}`); response.Code != http.StatusCreated {
		t.Fatalf("create status = %d", response.Code)
	}
	if err := store.Reset(); err != nil {
		t.Fatalf("reset store: %v", err)
	}
	restarted, err := Open(path)
	if err != nil {
		t.Fatalf("reopen reset store: %v", err)
	}
	list := request(t, testHandler(t, restarted), http.MethodGet, "/links", "")
	if list.Code != http.StatusOK || strings.TrimSpace(list.Body.String()) != "[]" {
		t.Fatalf("links after reset and restart = (%d, %s), want (200, [])", list.Code, list.Body.String())
	}
}

func TestDeletePersistsAcrossRestart(t *testing.T) {
	path := t.TempDir() + "/links.json"
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	handler := testHandler(t, store)
	if response := request(t, handler, http.MethodPost, "/links", `{"url":"https://example.org","code":"remove"}`); response.Code != http.StatusCreated {
		t.Fatalf("create status = %d", response.Code)
	}
	if response := request(t, handler, http.MethodDelete, "/links/remove", ""); response.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d", response.Code)
	}
	restarted, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	response := request(t, testHandler(t, restarted), http.MethodGet, "/remove", "")
	if response.Code != http.StatusNotFound {
		t.Fatalf("deleted code after restart status = %d, want 404", response.Code)
	}
}
