package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

const memobaseDeletionContract = "qiuqiu.memobase-erasure.v1"

type memobaseDeletionEvidence struct {
	Contract     string `json:"contract"`
	UserID       string `json:"user_id"`
	State        string `json:"state"`
	Fenced       bool   `json:"fenced"`
	InFlight     *int64 `json:"in_flight"`
	DatabaseRows *int64 `json:"database_rows"`
	RedisKeys    *int64 `json:"redis_keys"`
}

func (adapter *Memobase) DeleteUser(ctx context.Context, userID string) error {
	if !adapter.Configured() {
		return ErrUnavailable
	}
	remoteID := memobaseUserID(userID)
	status, _, err := adapter.deletionRequest(ctx, http.MethodDelete, remoteID)
	if err != nil {
		return err
	}
	if status != http.StatusNotFound && (status < 200 || status >= 300) {
		return fmt.Errorf("memobase: user purge status %d", status)
	}
	if err := adapter.VerifyUserDeletion(ctx, userID); err != nil {
		return err
	}
	adapter.userCacheMu.Lock()
	delete(adapter.userCache, userID)
	adapter.userCacheMu.Unlock()
	return nil
}

func (adapter *Memobase) VerifyUserDeletion(ctx context.Context, userID string) error {
	if !adapter.Configured() {
		return ErrUnavailable
	}
	remoteID := memobaseUserID(userID)
	status, envelope, err := adapter.deletionPathRequest(ctx, http.MethodGet, "/privacy/users/"+remoteID)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("memobase: user purge fence evidence unavailable")
	}
	var evidence memobaseDeletionEvidence
	if err := json.Unmarshal(envelope.Data, &evidence); err != nil {
		return fmt.Errorf("memobase: user purge invalid fence evidence")
	}
	if evidence.Contract != memobaseDeletionContract || evidence.UserID != remoteID || evidence.State != "completed" || !evidence.Fenced ||
		evidence.InFlight == nil || *evidence.InFlight != 0 || evidence.DatabaseRows == nil || *evidence.DatabaseRows != 0 || evidence.RedisKeys == nil || *evidence.RedisKeys != 0 {
		return fmt.Errorf("memobase: user purge fence unverified")
	}
	status, _, err = adapter.deletionRequest(ctx, http.MethodGet, remoteID)
	if err != nil {
		return err
	}
	if status != http.StatusNotFound {
		return fmt.Errorf("memobase: user purge absence unverified")
	}
	return nil
}

func (adapter *Memobase) deletionRequest(ctx context.Context, method, remoteID string) (int, memobaseResponse, error) {
	return adapter.deletionPathRequest(ctx, method, "/users/"+remoteID)
}

func (adapter *Memobase) deletionPathRequest(ctx context.Context, method, path string) (int, memobaseResponse, error) {
	request, err := http.NewRequestWithContext(ctx, method, adapter.baseURL+"/"+memobaseAPIVersion+path, nil)
	if err != nil {
		return 0, memobaseResponse{}, err
	}
	request.Header.Set("Authorization", "Bearer "+adapter.token)
	response, err := adapter.deletionHTTPClient.Do(request)
	if err != nil {
		return 0, memobaseResponse{}, fmt.Errorf("memobase: user purge transport: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxResponseBodyBytes))
		return response.StatusCode, memobaseResponse{}, nil
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return response.StatusCode, memobaseResponse{}, fmt.Errorf("memobase: user purge status %d", response.StatusCode)
	}
	var envelope memobaseResponse
	if response.StatusCode != http.StatusNoContent {
		if err := json.NewDecoder(io.LimitReader(response.Body, maxResponseBodyBytes)).Decode(&envelope); err != nil {
			return response.StatusCode, envelope, fmt.Errorf("memobase: user purge invalid response")
		}
	}
	if envelope.Errno == http.StatusNotFound {
		return http.StatusNotFound, envelope, nil
	}
	if envelope.Errno != 0 {
		return response.StatusCode, envelope, fmt.Errorf("memobase: user purge rejected code %d", envelope.Errno)
	}
	return response.StatusCode, envelope, nil
}
