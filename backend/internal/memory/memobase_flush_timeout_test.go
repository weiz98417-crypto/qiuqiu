package memory

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMemobaseFlushCanOutlastOrdinaryRequests(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/buffer/") || strings.HasSuffix(r.URL.Path, "/healthcheck") {
			time.Sleep(250 * time.Millisecond)
		}
		_, _ = w.Write(memobaseOK(`null`))
	}))
	defer server.Close()
	adapter := NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test", Timeout: 100 * time.Millisecond, FlushTimeout: time.Second})
	if err := adapter.Flush(context.Background(), "user-1"); err != nil {
		t.Fatalf("slow extraction should complete within its own budget: %v", err)
	}
	if err := adapter.CheckHealth(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ordinary calls must retain the shorter timeout, got %v", err)
	}
}

func TestMemobaseFlushRespectsItsBudgetAndCallerCancellation(t *testing.T) {
	for _, callerDeadline := range []bool{false, true} {
		t.Run(map[bool]string{false: "flush budget", true: "caller cancellation"}[callerDeadline], func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "/buffer/") {
					<-r.Context().Done()
					return
				}
				_, _ = w.Write(memobaseOK(`null`))
			}))
			defer server.Close()
			budget := 100 * time.Millisecond
			ctx := context.Background()
			if callerDeadline {
				budget = time.Second
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
				defer cancel()
			}
			adapter := NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test", FlushTimeout: budget})
			if err := adapter.Flush(ctx, "user-1"); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("flush must stop at the extraction or caller deadline, got %v", err)
			}
		})
	}
}
