package ws

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"qiuqiu/internal/auth"
	"qiuqiu/internal/config"

	"github.com/gorilla/websocket"
)

const authProtocolPrefix = "qiuqiu-auth."

type Hub struct {
	cfg                   *config.Config
	sessionAuthenticator  sessionAuthenticator
	operatorAuthenticator func(*http.Request) (auth.Claims, bool)
	mu                    sync.Mutex
	conns                 map[*websocket.Conn]string
	users                 map[*websocket.Conn]string
	ipCounts              map[string]int
}

type sessionAuthenticator interface {
	Authenticate(context.Context, string) (auth.Claims, error)
}

func NewHub(cfg *config.Config) *Hub {
	return &Hub{
		cfg:      cfg,
		conns:    make(map[*websocket.Conn]string),
		users:    make(map[*websocket.Conn]string),
		ipCounts: make(map[string]int),
	}
}

func (h *Hub) WithSessionAuthenticator(authenticator sessionAuthenticator) *Hub {
	h.sessionAuthenticator = authenticator
	return h
}

// WithOperatorAuthenticator shares the console's JWT and personal-token
// resolution with the operations stream, independently of user sessions.
func (h *Hub) WithOperatorAuthenticator(authenticator func(*http.Request) (auth.Claims, bool)) *Hub {
	h.operatorAuthenticator = authenticator
	return h
}

func (h *Hub) HandleHealth(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func (h *Hub) Upgrade(w http.ResponseWriter, r *http.Request) (*websocket.Conn, func(), error) {
	conn, release, _, err := h.upgradeWithIdentity(w, r)
	return conn, release, err
}

func (h *Hub) UpgradeWithIdentity(w http.ResponseWriter, r *http.Request) (*websocket.Conn, func(), auth.Claims, error) {
	return h.upgradeWithIdentity(w, r)
}

func (h *Hub) upgradeWithIdentity(w http.ResponseWriter, r *http.Request) (*websocket.Conn, func(), auth.Claims, error) {
	if !h.cfg.OriginAllowedForHost(r.Header.Get("Origin"), r.Host) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return nil, func() {}, auth.Claims{}, fmt.Errorf("origin not allowed")
	}

	token, protocol := requestToken(r)
	claims, sessionAuthenticated := h.authenticateSession(r, token)
	if h.cfg.SessionAuthRequired() && !sessionAuthenticated {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return nil, func() {}, auth.Claims{}, fmt.Errorf("unauthorized")
	}
	if !sessionAuthenticated && !h.allowLegacyConnection(r, token) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return nil, func() {}, auth.Claims{}, fmt.Errorf("unauthorized")
	}
	return h.upgradeAuthenticated(w, r, claims, protocol)
}

func (h *Hub) upgradeAuthenticated(w http.ResponseWriter, r *http.Request, claims auth.Claims, protocol string) (*websocket.Conn, func(), auth.Claims, error) {
	clientIP := remoteIP(r.RemoteAddr)
	h.mu.Lock()
	if h.ipCounts[clientIP] >= h.cfg.MaxConnsPerIP() {
		h.mu.Unlock()
		http.Error(w, "too many connections", http.StatusTooManyRequests)
		return nil, func() {}, auth.Claims{}, fmt.Errorf("too many connections")
	}
	h.ipCounts[clientIP]++
	h.mu.Unlock()

	releaseCount := func() {
		h.mu.Lock()
		h.ipCounts[clientIP]--
		if h.ipCounts[clientIP] <= 0 {
			delete(h.ipCounts, clientIP)
		}
		h.mu.Unlock()
	}

	responseHeader := http.Header{}
	if protocol != "" {
		responseHeader.Set("Sec-WebSocket-Protocol", protocol)
	}
	upgrader := websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
		CheckOrigin: func(request *http.Request) bool {
			return h.cfg.OriginAllowedForHost(request.Header.Get("Origin"), request.Host)
		},
	}
	conn, err := upgrader.Upgrade(w, r, responseHeader)
	if err != nil {
		releaseCount()
		return nil, func() {}, auth.Claims{}, err
	}

	conn.SetReadLimit(h.cfg.WSReadLimit())
	_ = conn.SetReadDeadline(time.Now().Add(time.Duration(h.cfg.WSReadTimeout()) * time.Second))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(time.Duration(h.cfg.WSReadTimeout()) * time.Second))
	})

	h.mu.Lock()
	h.conns[conn] = clientIP
	h.users[conn] = claims.Subject
	h.mu.Unlock()

	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() {
			h.mu.Lock()
			delete(h.conns, conn)
			delete(h.users, conn)
			h.mu.Unlock()
			releaseCount()
		})
	}
	return conn, release, claims, nil
}

func (h *Hub) CloseUser(userID string) {
	h.mu.Lock()
	connections := []*websocket.Conn{}
	for connection, subject := range h.users {
		if subject == userID {
			connections = append(connections, connection)
		}
	}
	h.mu.Unlock()
	for _, connection := range connections {
		_ = connection.Close()
	}
}

func (h *Hub) CloseAll() {
	h.mu.Lock()
	connections := []*websocket.Conn{}
	for connection := range h.conns {
		connections = append(connections, connection)
	}
	h.mu.Unlock()
	for _, connection := range connections {
		_ = connection.Close()
	}
}

func (h *Hub) authenticateSession(r *http.Request, token string) (auth.Claims, bool) {
	if h.sessionAuthenticator == nil || strings.TrimSpace(token) == "" {
		return auth.Claims{}, false
	}
	claims, err := h.sessionAuthenticator.Authenticate(r.Context(), token)
	if err != nil || !claims.HasScope(auth.ScopeUserChat) {
		return auth.Claims{}, false
	}
	return claims, true
}

func (h *Hub) allowLegacyConnection(r *http.Request, token string) bool {
	if !h.cfg.LegacyAuthAllowed() {
		return false
	}
	if token != "" {
		return h.cfg.OperatorTokenMatches(token)
	}
	if strings.EqualFold(h.cfg.Environment, "production") {
		return false
	}
	return h.cfg.AppToken == "" || sameOriginClient(r)
}

func sameOriginClient(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return false
	}
	parsed, err := url.Parse(origin)
	return err == nil && parsed.Scheme != "" && strings.EqualFold(parsed.Host, strings.TrimSpace(r.Host))
}

// UpgradeOps authenticates through the console's operator channel and checks
// TraceRead before upgrading. User-chat sessions never authenticate this route.
func (h *Hub) UpgradeOps(w http.ResponseWriter, r *http.Request) (*websocket.Conn, func(), error) {
	if !h.cfg.OriginAllowedForHost(r.Header.Get("Origin"), r.Host) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return nil, func() {}, fmt.Errorf("origin not allowed")
	}
	token, protocol := requestToken(r)
	var claims auth.Claims
	if h.operatorAuthenticator != nil {
		operatorRequest := r.Clone(r.Context())
		operatorRequest.Header.Set("Authorization", "Bearer "+token)
		var authenticated bool
		claims, authenticated = h.operatorAuthenticator(operatorRequest)
		if !authenticated {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return nil, func() {}, fmt.Errorf("unauthorized")
		}
		if !claims.HasScope(auth.ScopeOperatorTraceRead) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return nil, func() {}, errOpsForbidden
		}
	} else if !h.allowLegacyConnection(r, token) || !opsAuthorized(claims, token, h.cfg.OperatorTokenMatches) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return nil, func() {}, fmt.Errorf("unauthorized")
	}
	conn, release, _, err := h.upgradeAuthenticated(w, r, claims, protocol)
	return conn, release, err
}

// errOpsForbidden marks an authenticated identity without the required scope.
var errOpsForbidden = &websocket.CloseError{Code: websocket.ClosePolicyViolation, Text: "operator scope required"}

// opsAuthorized 报告一组 claims/令牌组合是否可订阅运营观测流。空 claims
// 走 legacy 通道：运营员静态令牌，或（matcher 为 nil 时的）开发档匿名。
func opsAuthorized(claims auth.Claims, token string, operatorTokenMatches func(string) bool) bool {
	if claims.HasScope(auth.ScopeOperatorTraceRead) {
		return true
	}
	if claims.Subject != "" {
		return false
	}
	if operatorTokenMatches == nil {
		return true
	}
	return operatorTokenMatches(token)
}

func (h *Hub) HandleWS(w http.ResponseWriter, r *http.Request) {
	conn, release, err := h.Upgrade(w, r)
	if err != nil {
		return
	}
	defer release()
	defer conn.Close()

	if err := conn.WriteJSON(map[string]string{"type": "welcome", "message": "connected"}); err != nil {
		return
	}

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			_, message, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var request map[string]interface{}
			if json.Unmarshal(message, &request) == nil && request["type"] == "ping" {
				if err := conn.WriteJSON(map[string]string{"type": "pong"}); err != nil {
					return
				}
			}
		}
	}()

	pingTicker := time.NewTicker(30 * time.Second)
	defer pingTicker.Stop()
	for {
		select {
		case <-readDone:
			return
		case <-pingTicker.C:
			_ = conn.SetWriteDeadline(time.Now().Add(time.Duration(h.cfg.WSWriteTimeout()) * time.Second))
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				log.Printf("ws ping error: %v", err)
				return
			}
		}
	}
}

func requestToken(r *http.Request) (string, string) {
	authorization := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(authorization, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(authorization, "Bearer ")), ""
	}
	for _, protocol := range websocket.Subprotocols(r) {
		if !strings.HasPrefix(protocol, authProtocolPrefix) {
			continue
		}
		encoded := strings.TrimPrefix(protocol, authProtocolPrefix)
		decoded, err := base64.RawURLEncoding.DecodeString(encoded)
		if err == nil {
			return string(decoded), protocol
		}
	}
	return "", ""
}

func tokenEqual(left, right string) bool {
	if len(left) != len(right) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(left), []byte(right)) == 1
}

func remoteIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err == nil {
		return host
	}
	return remoteAddr
}
