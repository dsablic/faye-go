package faye

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/dsablic/faye-go/memory"
	"github.com/dsablic/faye-go/protocol"
	"github.com/dsablic/faye-go/utils"
)

type Counters struct {
	Published           uint
	Sent                uint
	Clients             uint
	Failed              uint
	SubscriberByPattern uint
}

const (
	clientIDPrefix      = "client-"
	clientIDRandomBytes = 16
	publicPublisherID   = clientIDPrefix + "0"
)

func newClientID() string {
	random := make([]byte, clientIDRandomBytes)
	rand.Read(random)
	return clientIDPrefix + hex.EncodeToString(random)
}

type Engine struct {
	statistics   chan Counters
	clients      *memory.ClientRegister
	logger       utils.Logger
	published    uint64
	reapInterval time.Duration
	ticker       *time.Ticker
}

func NewEngine(logger utils.Logger, reapInterval time.Duration, statistics chan Counters) *Engine {
	engine := &Engine{
		statistics:   statistics,
		clients:      memory.NewClientRegister(),
		logger:       logger,
		published:    0,
		reapInterval: reapInterval,
		ticker:       time.NewTicker(reapInterval),
	}
	go engine.reap()
	return engine
}

func (m *Engine) SetMaxClients(max int) {
	m.clients.SetMaxClients(max)
}

func (m *Engine) GetClient(clientId string) *protocol.Client {
	return m.clients.GetClient(clientId)
}

func (m *Engine) NewClient(conn protocol.Connection) (*protocol.Client, error) {
	newClient := protocol.NewClient(newClientID(), m.logger)
	if err := m.clients.AddClient(newClient); err != nil {
		return nil, fmt.Errorf("failed to add client: %w", err)
	}
	return newClient, nil
}

func (m *Engine) Connect(request *protocol.Message, client *protocol.Client, conn protocol.Connection) {
	response := m.responseFromRequest(request)
	response["successful"] = true

	timeout := protocol.DefaultAdvice.Timeout

	response.Update(protocol.Message{
		"advice": protocol.DefaultAdvice,
	})
	client.Connect(timeout, 0, response, conn)
}

func (m *Engine) subscriptionResponse(request *protocol.Message) (protocol.Message, []string) {
	response := m.responseFromRequest(request)
	response["successful"] = true

	subscription := (*request)["subscription"]
	response["subscription"] = subscription

	var subs []string
	switch v := subscription.(type) {
	case []string:
		subs = v
	case []interface{}:
		for _, item := range v {
			if s, ok := item.(string); ok {
				subs = append(subs, s)
			}
		}
	case string:
		subs = []string{v}
	}

	return response, subs
}

func (m *Engine) SubscribeClient(request *protocol.Message, client *protocol.Client) {
	response, subs := m.subscriptionResponse(request)
	patterns := []string{}
	for _, s := range subs {
		if !protocol.NewChannel(s).IsService() {
			m.logger.Debugf("SUBSCRIBE %s subscription: %v", client.Id(), s)
			patterns = append(patterns, s)
		}
	}
	client.Subscribe(patterns)
	m.clients.AddSubscription(client, patterns)
	client.Send(response, request.Jsonp())
}

func (m *Engine) UnsubscribeClient(request *protocol.Message, client *protocol.Client) {
	response, subs := m.subscriptionResponse(request)
	patterns := []string{}
	for _, s := range subs {
		if !protocol.NewChannel(s).IsService() {
			m.logger.Debugf("UNSUBSCRIBE %s subscription: %v", client.Id(), s)
			patterns = append(patterns, s)
		}
	}
	client.Unsubscribe(patterns)
	m.clients.RemoveSubscription(client, patterns)
	client.Send(response, request.Jsonp())
}

func (m *Engine) Disconnect(request *protocol.Message, client *protocol.Client, conn protocol.Connection) {
	response := m.responseFromRequest(request)
	response["successful"] = true
	m.logger.Debugf("Client %s disconnected", client.Id())
	conn.Send([]protocol.Message{response})
}

func (m *Engine) Publish(request *protocol.Message, conn protocol.Connection) {
	response := m.responseFromRequest(request)
	response["successful"] = true
	data := (*request)["data"]
	channel := request.Channel()

	if jsonp := request.Jsonp(); jsonp != "" {
		conn.SendJsonp([]protocol.Message{response}, jsonp)
	} else {
		conn.Send([]protocol.Message{response})
	}

	msg := protocol.Message{}
	msg["channel"] = channel.Name()
	msg["data"] = data
	msg.SetClientId(publicPublisherID)
	m.logger.Debugf("PUBLISH from %s on %s", request.ClientId(), channel)
	m.clients.Publish(msg)
	atomic.AddUint64(&m.published, 1)
}

func (m *Engine) Handshake(request *protocol.Message, conn protocol.Connection) string {
	var newClientId string

	version, _ := (*request)["version"].(string)

	response := m.responseFromRequest(request)
	response["successful"] = false
	if version == protocol.BayeuxVersion {
		client, err := m.NewClient(conn)
		if err != nil {
			response["error"] = "Too many clients"
			m.logger.Warnf("Handshake rejected: %v", err)
		} else {
			newClientId = client.Id()
			update := protocol.Message{
				"channel":                  protocol.MetaPrefix + protocol.MetaHandshakeChannel,
				"version":                  protocol.BayeuxVersion,
				"advice":                   protocol.DefaultAdvice,
				"supportedConnectionTypes": []string{"websocket"},
				"successful":               true,
			}
			update.SetClientId(newClientId)
			response.Update(update)
		}
	} else {
		response["error"] = fmt.Sprintf("Only supported version is '%s'", protocol.BayeuxVersion)
	}

	if jsonp := request.Jsonp(); jsonp != "" {
		conn.SendJsonp([]protocol.Message{response}, jsonp)
	} else {
		conn.Send([]protocol.Message{response})
	}
	return newClientId
}

func (m *Engine) reap() {
	for range m.ticker.C {
		registerCounters := m.clients.Reap()
		c := Counters{}
		c.Clients = registerCounters.Clients
		c.Failed = uint(registerCounters.TotalFailed)
		c.Sent = uint(registerCounters.TotalSent)
		c.Published = uint(atomic.SwapUint64(&m.published, 0))
		c.SubscriberByPattern = uint(registerCounters.SubscriberByPatternCount)
		select {
		case m.statistics <- c:
		default:
			m.logger.Errorf("Statistics channel full")
		}
	}
}

func (m *Engine) responseFromRequest(request *protocol.Message) protocol.Message {
	response := protocol.Message{}
	response["channel"] = request.Channel().Name()
	if reqId, ok := (*request)["id"].(string); ok {
		response["id"] = reqId
	}

	return response
}
