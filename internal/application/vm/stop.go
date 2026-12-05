package vm

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
)

type StopVMInput struct {
	TenantID string
	VMID     string
}

type StopVMCommand struct {
	TenantID    string
	VMID        string
	OperationID string
	JobID       string
}

type StopVMRepository interface {
	RequestStop(
		ctx context.Context,
		command StopVMCommand,
	) error
}

type StopVMResult struct {
	VMID        string
	TenantID    string
	OperationID string
}

type StopVMUseCase struct {
	repository StopVMRepository
}

func NewStopVMUseCase(repository StopVMRepository) *StopVMUseCase {
	return &StopVMUseCase{
		repository: repository,
	}
}

func (uc *StopVMUseCase) Execute(
	ctx context.Context,
	input StopVMInput,
) (*StopVMResult, error) {
	if uc == nil || uc.repository == nil {
		return nil, fmt.Errorf("stop VM repository is required")
	}

	input.TenantID = strings.TrimSpace(input.TenantID)
	input.VMID = strings.TrimSpace(input.VMID)

	if input.TenantID == "" {
		return nil, fmt.Errorf("tenant ID is required")
	}

	if input.VMID == "" {
		return nil, fmt.Errorf("VM ID is required")
	}

	operationID, err := newStopUUID()
	if err != nil {
		return nil, fmt.Errorf("generate stop operation ID: %w", err)
	}

	jobID, err := newStopUUID()
	if err != nil {
		return nil, fmt.Errorf("generate stop job ID: %w", err)
	}

	command := StopVMCommand{
		TenantID:    input.TenantID,
		VMID:        input.VMID,
		OperationID: operationID,
		JobID:       jobID,
	}

	if err := uc.repository.RequestStop(ctx, command); err != nil {
		return nil, fmt.Errorf("request VM stop: %w", err)
	}

	return &StopVMResult{
		VMID:        input.VMID,
		TenantID:    input.TenantID,
		OperationID: operationID,
	}, nil
}

func newStopUUID() (string, error) {
	var id [16]byte

	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}

	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80

	return fmt.Sprintf(
		"%x-%x-%x-%x-%x",
		id[0:4],
		id[4:6],
		id[6:8],
		id[8:10],
		id[10:16],
	), nil
}
