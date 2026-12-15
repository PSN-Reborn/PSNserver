package realtime

import "sync"

type Event struct {
	Version int    `json:"version"`
	Type    string `json:"type"`
	Data    any    `json:"data"`
}

type Client struct {
	userID string
	events chan Event
	done   chan struct{}
}

func (c *Client) Events() <-chan Event  { return c.events }
func (c *Client) Done() <-chan struct{} { return c.done }

type Hub struct {
	mu      sync.Mutex
	clients map[string]map[*Client]struct{}
}

func NewHub() *Hub {
	return &Hub{clients: make(map[string]map[*Client]struct{})}
}

// Connect caps each account's queue footprint. The server separately limits
// total open sockets, including upgrades that have not yet joined the hub.
func (h *Hub) Connect(userID string) *Client {
	h.mu.Lock()
	defer h.mu.Unlock()
	group := h.clients[userID]
	if len(group) >= 8 {
		return nil
	}
	if group == nil {
		group = make(map[*Client]struct{})
		h.clients[userID] = group
	}
	client := &Client{userID: userID, events: make(chan Event, 32), done: make(chan struct{})}
	group[client] = struct{}{}
	return client
}

func (h *Hub) Disconnect(client *Client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.disconnect(client)
}

func (h *Hub) disconnect(client *Client) {
	group := h.clients[client.userID]
	if _, exists := group[client]; !exists {
		return
	}
	delete(group, client)
	close(client.done)
	if len(group) == 0 {
		delete(h.clients, client.userID)
	}
}

func (h *Hub) Publish(userID string, event Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for client := range h.clients[userID] {
		select {
		case client.events <- event:
		default:
			h.disconnect(client)
		}
	}
}

func (h *Hub) Online(userID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients[userID]) > 0
}

func (h *Hub) OnlineIDs() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	ids := make([]string, 0, len(h.clients))
	for id := range h.clients {
		ids = append(ids, id)
	}
	return ids
}
