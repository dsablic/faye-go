package protocol

import (
	"encoding/json"
	"net/http"
)

const BayeuxVersion = "1.0"

type Advice struct {
	Reconnect string `json:"reconnect"`
	Interval  int    `json:"interval"`
	Timeout   int    `json:"timeout"`
}

var DefaultAdvice = Advice{Reconnect: "retry", Interval: 0, Timeout: 25000}

type Message map[string]interface{}

func (m Message) Channel() Channel {
	if ch, ok := m["channel"].(string); ok {
		return Channel{ch}
	}
	return Channel{}
}

func (m Message) ClientId() string {
	clientId, _ := m["clientId"].(string)
	return clientId
}

func (m Message) Jsonp() string {
	if jsonp, ok := m["jsonp"].(string); ok {
		return jsonp
	}
	return ""
}

func (m Message) SetClientId(clientId string) {
	m["clientId"] = clientId
}

func (m Message) Update(update Message) {
	for k, v := range update {
		m[k] = v
	}
}

func (m Message) MarshalJSON() ([]byte, error) {
	filtered := make(map[string]interface{}, len(m))
	for k, v := range m {
		if k != requestKey {
			filtered[k] = v
		}
	}
	return json.Marshal(filtered)
}

const requestKey = "__http_request"

func (m Message) SetRequest(r *http.Request) {
	m[requestKey] = r
}

func (m Message) Request() *http.Request {
	if r, ok := m[requestKey].(*http.Request); ok {
		return r
	}
	return nil
}
