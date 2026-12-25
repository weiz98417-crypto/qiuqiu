package memory

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMemobaseDeleteUserDoesNotCreateAndVerifiesAbsence(t *testing.T) {
	var deleted atomic.Bool
	var creates atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing auth")
		}
		if request.Method == http.MethodGet && request.URL.Path == "/api/v1/privacy/users/"+memobaseUserID("user-1") {
			response.Write(memobaseOK(deletionAttestation("user-1")))
			return
		}
		if request.URL.Path != "/api/v1/users/"+memobaseUserID("user-1") {
			creates.Add(1)
			http.Error(response, "unexpected", http.StatusBadRequest)
			return
		}
		if request.Method == http.MethodDelete {
			deleted.Store(true)
			response.Write(memobaseOK(`{}`))
			return
		}
		if request.Method == http.MethodGet && deleted.Load() {
			http.Error(response, "absent", http.StatusNotFound)
			return
		}
		creates.Add(1)
	}))
	defer server.Close()
	adapter := NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test-token"})
	if err := adapter.DeleteUser(context.Background(), "user-1"); err != nil {
		t.Fatal(err)
	}
	if !deleted.Load() || creates.Load() != 0 {
		t.Fatalf("delete=%v creates=%d", deleted.Load(), creates.Load())
	}
}

func TestMemobaseDeletionUsesQuiescenceBudgetAndCallerCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodDelete {
			time.Sleep(35 * time.Millisecond)
			response.Write(memobaseOK(`{}`))
		} else if strings.HasPrefix(request.URL.Path, "/api/v1/privacy/users/") {
			response.Write(memobaseOK(deletionAttestation("slow-user")))
		} else {
			http.Error(response, "absent", http.StatusNotFound)
		}
	}))
	defer server.Close()
	adapter := NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "token", Timeout: time.Millisecond, DeletionTimeout: time.Second})
	if err := adapter.DeleteUser(context.Background(), "slow-user"); err != nil {
		t.Fatalf("deletion inherited interactive extraction timeout: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := adapter.DeleteUser(ctx, "slow-user"); !errors.Is(err, context.Canceled) {
		t.Fatalf("delete ignored caller cancellation: %v", err)
	}
}

func deletionAttestation(userID string) string {
	return fmt.Sprintf(`{"contract":"qiuqiu.memobase-erasure.v1","user_id":%q,"state":"completed","fenced":true,"in_flight":0,"database_rows":0,"redis_keys":0}`, memobaseUserID(userID))
}

func TestMemobaseDeleteUserRejectsIncompleteOrDirtyProviderEvidence(t *testing.T) {
	for _, evidence := range []string{
		`{}`,
		`{"contract":"qiuqiu.memobase-erasure.v1","user_id":"other","state":"completed","fenced":true,"in_flight":0,"database_rows":0,"redis_keys":0}`,
		fmt.Sprintf(`{"contract":"qiuqiu.memobase-erasure.v1","user_id":%q,"state":"completed","fenced":true}`, memobaseUserID("user-1")),
		fmt.Sprintf(`{"contract":"qiuqiu.memobase-erasure.v1","user_id":%q,"state":"pending","fenced":true,"in_flight":0,"database_rows":0,"redis_keys":0}`, memobaseUserID("user-1")),
		fmt.Sprintf(`{"contract":"qiuqiu.memobase-erasure.v1","user_id":%q,"state":"completed","fenced":false,"in_flight":0,"database_rows":0,"redis_keys":0}`, memobaseUserID("user-1")),
		fmt.Sprintf(`{"contract":"qiuqiu.memobase-erasure.v1","user_id":%q,"state":"completed","fenced":true,"in_flight":1,"database_rows":0,"redis_keys":0}`, memobaseUserID("user-1")),
		fmt.Sprintf(`{"contract":"qiuqiu.memobase-erasure.v1","user_id":%q,"state":"completed","fenced":true,"in_flight":0,"database_rows":1,"redis_keys":0}`, memobaseUserID("user-1")),
		fmt.Sprintf(`{"contract":"qiuqiu.memobase-erasure.v1","user_id":%q,"state":"completed","fenced":true,"in_flight":0,"database_rows":0,"redis_keys":1}`, memobaseUserID("user-1")),
	} {
		t.Run(evidence, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
				if request.Method == http.MethodDelete {
					response.Write(memobaseOK(`{}`))
				} else if request.URL.Path == "/api/v1/privacy/users/"+memobaseUserID("user-1") {
					response.Write(memobaseOK(evidence))
				} else {
					http.Error(response, "absent", http.StatusNotFound)
				}
			}))
			defer server.Close()
			adapter := NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test-token"})
			if err := adapter.DeleteUser(context.Background(), "user-1"); err == nil {
				t.Fatal("absence or incomplete provider evidence cannot complete deletion")
			}
		})
	}
}

func TestMemobaseDeleteUserRejectsUnpatchedProvider(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodDelete {
			response.Write(memobaseOK(`{}`))
		} else {
			http.Error(response, "absent", http.StatusNotFound)
		}
	}))
	defer server.Close()
	if err := NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test-token"}).DeleteUser(context.Background(), "user-1"); err == nil {
		t.Fatal("unpatched provider must not be treated as verified deletion")
	}
}

func TestMemobaseDeleteUserKeepsFailureWhenUserRemains(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) { response.Write(memobaseOK(`{}`)) }))
	defer server.Close()
	adapter := NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test-token"})
	if err := adapter.DeleteUser(context.Background(), "user-1"); err == nil {
		t.Fatal("remaining user cannot be completed")
	}
	if err := NewMemobase(MemobaseConfig{}).DeleteUser(context.Background(), "user-1"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("disabled delete=%v", err)
	}
}
