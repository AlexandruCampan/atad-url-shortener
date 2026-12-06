package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"atad-project/internal/shortener"
)

func TestCommonRoutesAndReset(t *testing.T) {
	handler := newHandler(shortener.New())

	health := httptest.NewRecorder()
	handler.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/health", nil))
	if health.Code != http.StatusOK {
		t.Fatalf("GET /health status = %d, want %d", health.Code, http.StatusOK)
	}
	var healthBody struct {
		Status string `json:"status"`
		Uptime int    `json:"uptime_seconds"`
	}
	if err := json.Unmarshal(health.Body.Bytes(), &healthBody); err != nil {
		t.Fatalf("decode health response: %v", err)
	}
	if healthBody.Status != "ok" || healthBody.Uptime < 0 {
		t.Fatalf("unexpected health response: %+v", healthBody)
	}

	version := httptest.NewRecorder()
	handler.ServeHTTP(version, httptest.NewRequest(http.MethodGet, "/version", nil))
	if version.Code != http.StatusOK {
		t.Fatalf("GET /version status = %d, want %d", version.Code, http.StatusOK)
	}
	for _, field := range []string{`"app"`, `"version"`, `"commit"`, `"built_at"`} {
		if !strings.Contains(version.Body.String(), field) {
			t.Errorf("version response missing %s: %s", field, version.Body.String())
		}
	}

	root := httptest.NewRecorder()
	handler.ServeHTTP(root, httptest.NewRequest(http.MethodGet, "/", nil))
	if root.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want %d", root.Code, http.StatusOK)
	}
	for _, detail := range []string{"URL Shortener with Analytics", "Campan Alexandru", "Group: -", "Student ID: M374802", "Project 1"} {
		if !strings.Contains(root.Body.String(), detail) {
			t.Errorf("identity page missing %q", detail)
		}
	}

	create := httptest.NewRecorder()
	handler.ServeHTTP(create, httptest.NewRequest(http.MethodPost, "/links", strings.NewReader(`{"url":"https://example.org","code":"reset-me"}`)))
	if create.Code != http.StatusCreated {
		t.Fatalf("create before reset status = %d, want %d", create.Code, http.StatusCreated)
	}
	reset := httptest.NewRecorder()
	handler.ServeHTTP(reset, httptest.NewRequest(http.MethodPost, "/reset", nil))
	if reset.Code != http.StatusNoContent {
		t.Fatalf("POST /reset status = %d, want %d", reset.Code, http.StatusNoContent)
	}
	list := httptest.NewRecorder()
	handler.ServeHTTP(list, httptest.NewRequest(http.MethodGet, "/links", nil))
	if list.Code != http.StatusOK || strings.TrimSpace(list.Body.String()) != "[]" {
		t.Fatalf("links after reset = (%d, %s), want (200, [])", list.Code, list.Body.String())
	}
}

func TestCreateRejectsCodesOccupiedByGetRoutes(t *testing.T) {
	handler := newHandler(shortener.New())
	for _, code := range []string{"health", "version", "links"} {
		t.Run(code, func(t *testing.T) {
			body := strings.NewReader(`{"url":"https://example.org","code":"` + code + `"}`)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/links", body))
			if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"error":"conflict"`) {
				t.Fatalf("create response = (%d, %s), want 409 conflict", response.Code, response.Body.String())
			}
		})
	}
}
