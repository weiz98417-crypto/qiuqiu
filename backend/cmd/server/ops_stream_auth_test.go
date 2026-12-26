package main

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"qiuqiu/internal/auth"
	"qiuqiu/internal/consoleauth"
	"qiuqiu/internal/interaction"
	"qiuqiu/internal/ws"

	"github.com/gorilla/websocket"
)

func TestOpsStreamUsesConsoleAuthentication(t *testing.T) {
	harness := newAuthHarness(t)
	harness.seedOperators(t)
	seedPasswordOperator(t, harness, "login-director", "director-pass-01", time.Now().UTC())
	seedPasswordOperator(t, harness, "temporary-director", "temporary-pass-01", time.Time{})
	loginToken := func(name, password string) string {
		t.Helper()
		response := harness.login(t, name, password)
		if response.Code != http.StatusOK {
			t.Fatalf("login status = %d", response.Code)
		}
		return decodeBody(t, response)["accessToken"].(string)
	}
	access := loginToken("login-director", "director-pass-01")
	temporary := loginToken("temporary-director", "temporary-pass-01")
	expired, err := consoleauth.SignJWT(consoleauth.Claims{
		Sub: "login-director", PasswordSet: true, Scopes: []string{auth.ScopeOperatorTraceRead},
	}, authTestSecret, -time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := auth.NewManager(auth.NewMemoryStore(), "ops-stream-user-session-key-0123456789")
	if err != nil {
		t.Fatal(err)
	}
	user, err := manager.IssueAnonymous(context.Background(), "ops-stream-user-device")
	if err != nil {
		t.Fatal(err)
	}

	// Session-only user WebSockets and console WebSockets use distinct channels.
	harness.cfg.Environment = "production"
	harness.cfg.AuthMode = "session"
	authz := newOperatorAuthz(harness.cfg, harness.operators).withJWTSecret(authTestSecret)
	hub := ws.NewHub(harness.cfg).WithSessionAuthenticator(manager).WithOperatorAuthenticator(authz.claims)
	stream := NewOpsStream(16)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go stream.Run(ctx)
	mux := http.NewServeMux()
	mux.HandleFunc("/ws/ops", handleOpsStream(hub, stream))
	mux.HandleFunc("/ws/user", hub.HandleWS)
	server := httptest.NewServer(mux)
	defer server.Close()
	defer hub.CloseAll()
	baseURL := "ws" + strings.TrimPrefix(server.URL, "http")

	for _, test := range []struct {
		name   string
		token  string
		path   string
		origin string
		status int
	}{
		{name: "password login JWT", token: access, status: http.StatusSwitchingProtocols},
		{name: "director personal token", token: consoleDirectorToken, status: http.StatusSwitchingProtocols},
		{name: "auditor personal token", token: consoleAuditorToken, status: http.StatusSwitchingProtocols},
		{name: "first login requires password change", token: temporary, status: http.StatusForbidden},
		{name: "expired operator JWT", token: expired, status: http.StatusUnauthorized},
		{name: "user chat session", token: user.AccessToken, status: http.StatusUnauthorized},
		{name: "unknown token", token: "unknown", status: http.StatusUnauthorized},
		{name: "missing token", status: http.StatusUnauthorized},
		{name: "query token rejected", path: "/ws/ops?token=" + access, status: http.StatusUnauthorized},
		{name: "untrusted origin", token: access, origin: "https://untrusted.example", status: http.StatusForbidden},
		{name: "operator JWT cannot enter user websocket", token: access, path: "/ws/user", status: http.StatusUnauthorized},
		{name: "operator token cannot enter user websocket", token: consoleDirectorToken, path: "/ws/user", status: http.StatusUnauthorized},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := test.path
			if path == "" {
				path = "/ws/ops"
			}
			dialer := websocket.Dialer{HandshakeTimeout: time.Second}
			protocol := ""
			if test.token != "" {
				protocol = "qiuqiu-auth." + base64.RawURLEncoding.EncodeToString([]byte(test.token))
				dialer.Subprotocols = []string{protocol}
			}
			headers := http.Header{}
			if test.origin != "" {
				headers.Set("Origin", test.origin)
			}
			conn, response, err := dialer.Dial(baseURL+path, headers)
			if response == nil || response.StatusCode != test.status {
				t.Fatalf("handshake status: response=%v err=%v, want %d", response, err, test.status)
			}
			if test.status != http.StatusSwitchingProtocols {
				if response.Body != nil {
					response.Body.Close()
				}
				if err == nil {
					conn.Close()
					t.Fatal("denied authentication upgraded the connection")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if conn.Subprotocol() != protocol {
				t.Fatal("authentication subprotocol was not negotiated")
			}
			conn.SetReadDeadline(time.Now().Add(time.Second))
			var welcome map[string]string
			if err := conn.ReadJSON(&welcome); err != nil || welcome["stream"] != "ops" {
				t.Fatalf("ops welcome: %v, err=%v", welcome, err)
			}
			// Wait until the server has attached the welcomed connection.
			deadline := time.Now().Add(time.Second)
			for {
				stream.mu.Lock()
				attached := false
				for writer := range stream.writers {
					if serverWriter, ok := writer.(*opsSocketWriter); ok && serverWriter.conn.RemoteAddr().String() == conn.LocalAddr().String() {
						attached = true
						break
					}
				}
				stream.mu.Unlock()
				if attached {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("welcomed connection was not subscribed")
				}
				time.Sleep(time.Millisecond)
			}
			stream.Observe(interaction.Event{Kind: interaction.KindSignal, MatchID: "ops-auth-match", UserID: "ops-auth-user", CreatedAt: time.Now()})
			var event OpsEventWire
			if err := conn.ReadJSON(&event); err != nil || event.Type != "ops_event" || event.MatchID != "ops-auth-match" {
				t.Fatalf("ops event after authenticated handshake: %+v, err=%v", event, err)
			}
		})
	}
}
