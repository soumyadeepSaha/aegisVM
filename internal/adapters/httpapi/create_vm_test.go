package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	applicationvm "github.com/soumyadeepSaha/aegisVM/internal/application/vm"
	"github.com/soumyadeepSaha/aegisVM/internal/domain/idempotency"
	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
)

type createVMReadinessStub struct{}

func (createVMReadinessStub) Ping(context.Context) error {
	return nil
}

type fakeVMCreationUseCase struct {
	result *applicationvm.CreateVMResult
	err    error
	input  applicationvm.CreateVMInput
	calls  int
}

func (f *fakeVMCreationUseCase) Execute(
	ctx context.Context,
	input applicationvm.CreateVMInput,
) (*applicationvm.CreateVMResult, error) {
	f.calls++
	f.input = input
	return f.result, f.err
}

func TestCreateVMReturnsAccepted(t *testing.T) {
	useCase := &fakeVMCreationUseCase{
		result: &applicationvm.CreateVMResult{
			VM: &domainvm.VM{
				ID:       "vm-generated-001",
				TenantID: "tenant-001",
				CPU:      2,
				MemoryMB: 4096,
				State:    domainvm.StateRequested,
			},
			OperationID: "operation-001",
			Replayed:    false,
		},
	}

	router := NewRouter(createVMReadinessStub{}, useCase)

	body := `{"tenant_id":"tenant-001","cpu":2,"memory_mb":4096}`
	request := httptest.NewRequest(http.MethodPost, "/v1/vms", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", "request-001")

	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusAccepted {
		t.Fatalf("expected status 202, got %d: %s", response.Code, response.Body.String())
	}

	var result createVMResponse
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if result.ID != "vm-generated-001" {
		t.Errorf("unexpected VM ID: %s", result.ID)
	}
	if result.OperationID != "operation-001" {
		t.Errorf("unexpected operation ID: %s", result.OperationID)
	}
	if result.State != domainvm.StateRequested {
		t.Errorf("unexpected state: %s", result.State)
	}
	if result.Replayed {
		t.Error("first request should not be a replay")
	}
	if useCase.calls != 1 {
		t.Errorf("expected one use case call, got %d", useCase.calls)
	}
	if useCase.input.IdempotencyKey != "request-001" {
		t.Error("idempotency key was not forwarded")
	}
	if useCase.input.TenantID != "tenant-001" {
		t.Error("tenant ID was not forwarded")
	}
}

func TestCreateVMRequiresIdempotencyKey(t *testing.T) {
	useCase := &fakeVMCreationUseCase{}
	router := NewRouter(createVMReadinessStub{}, useCase)

	request := httptest.NewRequest(
		http.MethodPost,
		"/v1/vms",
		strings.NewReader(`{"tenant_id":"tenant-001","cpu":2,"memory_mb":4096}`),
	)
	request.Header.Set("Content-Type", "application/json")

	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", response.Code)
	}
	if useCase.calls != 0 {
		t.Error("use case should not run without an idempotency key")
	}
}

func TestCreateVMRejectsInvalidJSON(t *testing.T) {
	useCase := &fakeVMCreationUseCase{}
	router := NewRouter(createVMReadinessStub{}, useCase)

	request := httptest.NewRequest(http.MethodPost, "/v1/vms", strings.NewReader(`{"tenant_id":`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", "request-001")

	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", response.Code)
	}
	if useCase.calls != 0 {
		t.Error("use case should not run for invalid JSON")
	}
}

func TestCreateVMRejectsUnknownJSONFields(t *testing.T) {
	useCase := &fakeVMCreationUseCase{}
	router := NewRouter(createVMReadinessStub{}, useCase)

	body := `{"tenant_id":"tenant-001","cpu":2,"memory_mb":4096,"unknown_field":"unexpected"}`
	request := httptest.NewRequest(http.MethodPost, "/v1/vms", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", "request-001")

	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", response.Code)
	}
	if useCase.calls != 0 {
		t.Error("use case should not run for unknown fields")
	}
}

func TestCreateVMRejectsUnsupportedContentType(t *testing.T) {
	useCase := &fakeVMCreationUseCase{}
	router := NewRouter(createVMReadinessStub{}, useCase)

	request := httptest.NewRequest(http.MethodPost, "/v1/vms", strings.NewReader(`{}`))
	request.Header.Set("Content-Type", "text/plain")
	request.Header.Set("Idempotency-Key", "request-001")

	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected status 415, got %d", response.Code)
	}
	if useCase.calls != 0 {
		t.Error("use case should not run for unsupported content type")
	}
}

func TestCreateVMMapsIdempotencyConflictTo409(t *testing.T) {
	useCase := &fakeVMCreationUseCase{err: idempotency.ErrIdempotencyConflict}
	router := NewRouter(createVMReadinessStub{}, useCase)

	request := validCreateVMRequest()
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusConflict {
		t.Fatalf("expected status 409, got %d", response.Code)
	}
}

func TestCreateVMMapsUnknownCommitOutcomeTo503(t *testing.T) {
	useCase := &fakeVMCreationUseCase{err: applicationvm.ErrCommitOutcomeUnknown}
	router := NewRouter(createVMReadinessStub{}, useCase)

	request := validCreateVMRequest()
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected status 503, got %d", response.Code)
	}
	if response.Header().Get("Retry-After") != "1" {
		t.Error("expected Retry-After header to be 1")
	}
}

func TestCreateVMMapsUnexpectedErrorTo500(t *testing.T) {
	useCase := &fakeVMCreationUseCase{err: errors.New("database connection failed")}
	router := NewRouter(createVMReadinessStub{}, useCase)

	request := validCreateVMRequest()
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusInternalServerError {
		t.Fatalf("expected status 500, got %d", response.Code)
	}
}

func validCreateVMRequest() *http.Request {
	body := `{"tenant_id":"tenant-001","cpu":2,"memory_mb":4096}`
	request := httptest.NewRequest(http.MethodPost, "/v1/vms", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", "request-001")
	return request
}
