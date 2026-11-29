package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

type mockReadinessChecker struct {
	err       error
	pingCalls int
}

func (m *mockReadinessChecker) Ping(ctx context.Context) error {
	m.pingCalls++
	return m.err
}

func TestHealthz(t *testing.T) {
	checker := &mockReadinessChecker{}
	router := NewRouter(checker, nil)

	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	response := httptest.NewRecorder()

	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.Code)
	}

	if checker.pingCalls != 0 {
		t.Fatal("health check should not ping PostgreSQL")
	}
}

func TestReadyzWhenDatabaseIsAvailable(t *testing.T) {
	checker := &mockReadinessChecker{}
	router := NewRouter(checker, nil)

	request := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	response := httptest.NewRecorder()

	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.Code)
	}

	if checker.pingCalls != 1 {
		t.Fatalf("expected one database ping, got %d", checker.pingCalls)
	}
}

func TestReadyzWhenDatabaseIsUnavailable(t *testing.T) {
	checker := &mockReadinessChecker{
		err: errors.New("database unavailable"),
	}

	router := NewRouter(checker, nil)

	request := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	response := httptest.NewRecorder()

	router.ServeHTTP(response, request)

	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected status %d, got %d",
			http.StatusServiceUnavailable, response.Code)
	}

	if checker.pingCalls != 1 {
		t.Fatalf("expected one database ping, got %d", checker.pingCalls)
	}
}
