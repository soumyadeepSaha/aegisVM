package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	applicationvm "github.com/soumyadeepSaha/aegisVM/internal/application/vm"
	"github.com/soumyadeepSaha/aegisVM/internal/domain/idempotency"
	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
)

// ReadinessChecker verifies whether a dependency is available.
type ReadinessChecker interface {
	Ping(ctx context.Context) error
}

// VMCreationUseCase is the application capability required by this HTTP adapter.
type VMCreationUseCase interface {
	Execute(
		ctx context.Context,
		input applicationvm.CreateVMInput,
	) (*applicationvm.CreateVMResult, error)
}

type createVMRequest struct {
	TenantID string `json:"tenant_id"`
	CPU      int    `json:"cpu"`
	MemoryMB int    `json:"memory_mb"`
}

type createVMResponse struct {
	ID          string         `json:"id"`
	TenantID    string         `json:"tenant_id"`
	CPU         int            `json:"cpu"`
	MemoryMB    int            `json:"memory_mb"`
	State       domainvm.State `json:"state"`
	OperationID string         `json:"operation_id"`
	Replayed    bool           `json:"replayed"`
}

type errorResponse struct {
	Error string `json:"error"`
}

// NewRouter constructs the AegisVM HTTP router.
func NewRouter(
	checker ReadinessChecker,
	createVM VMCreationUseCase,
) http.Handler {
	router := chi.NewRouter()

	router.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{
			"status": "alive",
		})
	})

	router.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		if err := checker.Ping(ctx); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{
				"status": "not_ready",
			})
			return
		}

		writeJSON(w, http.StatusOK, map[string]string{
			"status": "ready",
		})
	})

	router.Post("/v1/vms", createVMHandler(createVM))

	return router
}

func createVMHandler(useCase VMCreationUseCase) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		contentType := r.Header.Get("Content-Type")
		mediaType, _, err := mime.ParseMediaType(contentType)
		if err != nil || mediaType != "application/json" {
			writeError(w, http.StatusUnsupportedMediaType,
				"Content-Type must be application/json")
			return
		}

		idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if idempotencyKey == "" {
			writeError(w, http.StatusBadRequest,
				"Idempotency-Key header is required")
			return
		}

		if len(idempotencyKey) > 255 {
			writeError(w, http.StatusBadRequest,
				"Idempotency-Key must not exceed 255 characters")
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)

		var request createVMRequest
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()

		if err := decoder.Decode(&request); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON request body")
			return
		}

		// Reject a second JSON value or any trailing non-whitespace content.
		if err := decoder.Decode(&struct{}{}); err != io.EOF {
			writeError(w, http.StatusBadRequest,
				"request body must contain exactly one JSON object")
			return
		}

		request.TenantID = strings.TrimSpace(request.TenantID)
		if request.TenantID == "" {
			writeError(w, http.StatusBadRequest, "tenant_id is required")
			return
		}
		if request.CPU <= 0 {
			writeError(w, http.StatusBadRequest, "cpu must be greater than zero")
			return
		}
		if request.MemoryMB <= 0 {
			writeError(w, http.StatusBadRequest,
				"memory_mb must be greater than zero")
			return
		}

		result, err := useCase.Execute(r.Context(), applicationvm.CreateVMInput{
			TenantID:       request.TenantID,
			CPU:            request.CPU,
			MemoryMB:       request.MemoryMB,
			IdempotencyKey: idempotencyKey,
		})
		if err != nil {
			switch {
			case errors.Is(err, idempotency.ErrIdempotencyConflict):
				writeError(w, http.StatusConflict,
					"this Idempotency-Key was already used for a different request")

			case errors.Is(err, applicationvm.ErrCommitOutcomeUnknown):
				w.Header().Set("Retry-After", "1")
				writeError(w, http.StatusServiceUnavailable,
					"creation outcome is unknown; retry using the same Idempotency-Key")

			case errors.Is(err, domainvm.ErrInvalidVMID),
				errors.Is(err, domainvm.ErrInvalidTenantID),
				errors.Is(err, domainvm.ErrInvalidCPU),
				errors.Is(err, domainvm.ErrInvalidMemory):
				writeError(w, http.StatusBadRequest, err.Error())

			default:
				writeError(w, http.StatusInternalServerError,
					"could not create VM")
			}
			return
		}

		vm := result.VM

		writeJSON(w, http.StatusAccepted, createVMResponse{
			ID:          vm.ID,
			TenantID:    vm.TenantID,
			CPU:         vm.CPU,
			MemoryMB:    vm.MemoryMB,
			State:       vm.State,
			OperationID: result.OperationID,
			Replayed:    result.Replayed,
		})
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, errorResponse{Error: message})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
