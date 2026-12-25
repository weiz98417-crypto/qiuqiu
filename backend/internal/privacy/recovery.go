package privacy

import (
	"context"
	"errors"
)

var ErrRecoveryNotAllowed = errors.New("deletion recovery requires an existing incomplete deletion")

func (service *Service) RecoverDeletion(ctx context.Context, userID string) (Status, error) {
	status, err := service.Status(ctx, userID)
	if err != nil {
		return Status{}, err
	}
	if status.Status == "completed" {
		return status, nil
	}
	if status.Status != "pending" && status.Status != "failed" {
		return Status{}, ErrRecoveryNotAllowed
	}
	return service.RequestDeletion(ctx, userID, "user_request")
}
