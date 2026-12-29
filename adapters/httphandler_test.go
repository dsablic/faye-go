package adapters

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/dsablic/faye-go"
	"github.com/dsablic/faye-go/protocol"
	"github.com/gorilla/websocket"
)

const handshake = `[{"channel":"/meta/handshake","version":"1.0"}]`

type discardLogger struct{}

func (discardLogger) Debugf(string, ...interface{}) {}
func (discardLogger) Infof(string, ...interface{})  {}
func (discardLogger) Warnf(string, ...interface{})  {}
func (discardLogger) Errorf(string, ...interface{}) {}
func (discardLogger) Fatalf(string, ...interface{}) {}
func (discardLogger) Panicf(string, ...interface{}) {}

type panickingValidator struct{}

func (panickingValidator) SubscribeValid(*protocol.Message) bool { return true }
func (panickingValidator) PublishValid(*protocol.Message) bool   { panic("validator failed") }

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	engine := faye.NewEngine(discardLogger{}, time.Minute, make(chan faye.Counters, 1))
	server := httptest.NewServer(FayeHandler(faye.NewServer(discardLogger{}, engine, panickingValidator{})))
	t.Cleanup(server.Close)
	return server
}

func post(t *testing.T, server *httptest.Server, contentType, body string) string {
	t.Helper()
	client := http.Client{Timeout: 5 * time.Second}
	response, err := client.Post(server.URL, contentType, strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer response.Body.Close()
	content, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return string(content)
}

func dial(t *testing.T, server *httptest.Server) *websocket.Conn {
	t.Helper()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { ws.Close() })
	if err := ws.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	return ws
}

func exchange(t *testing.T, ws *websocket.Conn, message string) string {
	t.Helper()
	if err := ws.WriteMessage(websocket.TextMessage, []byte(message)); err != nil {
		t.Fatalf("write: %v", err)
	}
	_, reply, err := ws.ReadMessage()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return string(reply)
}

func TestBadHTTPRequestsAreRefusedWithoutStoppingTheServer(t *testing.T) {
	const (
		form     = "application/x-www-form-urlencoded"
		jsonType = "application/json"
	)
	tests := []struct {
		name        string
		contentType string
		body        string
	}{
		{"null in a form message list", form, url.Values{"message": {"[null]"}}.Encode()},
		{"null as a nested message string", jsonType, `{"message":"null"}`},
		{"null as a nested message", jsonType, `{"message":null}`},
		{"null in a message list", jsonType, `[null]`},
		{"message that makes a handler panic", jsonType, `{"channel":"/a/b","data":1}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newTestServer(t)
			if got := post(t, server, tt.contentType, tt.body); !strings.Contains(got, `"error"`) {
				t.Errorf("response = %q, want an error", got)
			}
			if got := post(t, server, jsonType, handshake); !strings.Contains(got, `"successful":true`) {
				t.Errorf("handshake afterwards = %q, want it to succeed", got)
			}
		})
	}
}

func TestBadWebSocketMessagesKeepTheConnection(t *testing.T) {
	for _, message := range []string{`{"message":"null"}`, `[null]`, `{"channel":"/a/b","data":1}`} {
		t.Run(message, func(t *testing.T) {
			ws := dial(t, newTestServer(t))
			if got := exchange(t, ws, message); !strings.Contains(got, `"error"`) {
				t.Errorf("reply = %q, want an error", got)
			}
			if got := exchange(t, ws, handshake); !strings.Contains(got, `"successful":true`) {
				t.Errorf("handshake afterwards = %q, want it to succeed", got)
			}
		})
	}
}

func TestWebSocketMessageSizeLimit(t *testing.T) {
	const limit = 1 << 20
	padded := func(size int) string { return strings.Repeat(" ", size-len(handshake)) + handshake }
	server := newTestServer(t)

	if got := exchange(t, dial(t, server), padded(limit)); !strings.Contains(got, `"successful":true`) {
		t.Errorf("message at the limit got %q, want a successful handshake", got)
	}

	ws := dial(t, server)
	if err := ws.WriteMessage(websocket.TextMessage, []byte(padded(limit+1))); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, reply, err := ws.ReadMessage(); err == nil {
		t.Errorf("message over the limit got %q, want the connection closed", reply)
	}
}
