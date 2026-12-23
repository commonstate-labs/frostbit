package main

import (
	"dex/interfaces"
	"dex/keys"
	"dex/logs"
	"dex/pb"
	"dex/queryevents"
	"dex/types"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

                                                                        
                                                                                                                          
type eventsStreamMsg struct {
	Type      string `json:"type"`
	Height    uint64 `json:"height,omitempty"`
	BlockID   string `json:"block_id,omitempty"`
	Miner     string `json:"miner,omitempty"`
	TxCount   int    `json:"tx_count,omitempty"`
	Timestamp int64  `json:"ts,omitempty"`
	Count     int    `json:"count,omitempty"`
}

const (
	defaultMaxEventsClients = 32
	eventsClientSendBuf     = 64
)

type eventsClient struct {
	conn      *websocket.Conn
	send      chan []byte
	done      chan struct{}
	closeOnce sync.Once
}

func (c *eventsClient) close() {
	if c == nil {
		return
	}
	c.closeOnce.Do(func() {
		                                                                                            
		                                           
		close(c.done)
		_ = c.conn.Close()
	})
}

                                                                                                  
type eventsHub struct {
	marketRevision func() uint64
	mu             sync.RWMutex
	clients        map[*eventsClient]struct{}
	reserved       int
	maxClients     int
	closed         bool
	upgrader       websocket.Upgrader
	once           sync.Once
}

func newEventsHub() *eventsHub {
	return &eventsHub{
		clients:    make(map[*eventsClient]struct{}),
		maxClients: defaultMaxEventsClients,
		upgrader:   websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }},
	}
}

func (h *eventsHub) effectiveMaxClients() int {
	if h.maxClients > 0 {
		return h.maxClients
	}
	return defaultMaxEventsClients
}

                                                                               
                                                               
func (h *eventsHub) attach(bus interfaces.EventBus) {
	if bus == nil {
		return
	}
	h.once.Do(func() {
		bus.Subscribe(types.EventBlockFinalized, h.onBlockFinalized)
		bus.Subscribe(types.EventSyncComplete, h.onSyncComplete)
	})
}

func (h *eventsHub) onBlockFinalized(ev interfaces.Event) {
	msg := eventsStreamMsg{Type: string(types.EventBlockFinalized), Timestamp: time.Now().UnixMilli()}
	switch d := ev.Data().(type) {
	case *types.Block:
		if d != nil {
			msg.Height = d.Header.Height
			msg.BlockID = d.ID
			msg.Miner = keys.MinerAddress(d.Header.Miner)
			msg.TxCount = len(d.Transactions)
		}
	case *pb.Block:
		if d != nil && d.Header != nil {
			msg.Height = d.Header.Height
			msg.BlockID = d.BlockHash
			msg.Miner = keys.MinerAddress(d.Header.Miner)
			msg.TxCount = len(d.Body)
		}
	}
	h.broadcast(msg)
}

func (h *eventsHub) onSyncComplete(ev interfaces.Event) {
	msg := eventsStreamMsg{Type: string(types.EventSyncComplete), Timestamp: time.Now().UnixMilli()}
	if n, ok := ev.Data().(int); ok {
		msg.Count = n
	}
	h.broadcast(msg)
}

func (h *eventsHub) broadcast(msg eventsStreamMsg) {
	data, err := json.Marshal(msg)
	if err != nil {
		return
	}
	h.mu.RLock()
	for c := range h.clients {
		select {
		case c.send <- data:
		default:                                                                         
		}
	}
	h.mu.RUnlock()
}

func (h *eventsHub) reserveSlot() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || len(h.clients)+h.reserved >= h.effectiveMaxClients() {
		return false
	}
	h.reserved++
	return true
}

func (h *eventsHub) releaseSlot() {
	h.mu.Lock()
	if h.reserved > 0 {
		h.reserved--
	}
	h.mu.Unlock()
}

func (h *eventsHub) commitClient(c *eventsClient) bool {
	h.mu.Lock()
	if h.reserved > 0 {
		h.reserved--
	}
	if h.closed {
		h.mu.Unlock()
		c.close()
		return false
	}
	if h.clients == nil {
		h.clients = make(map[*eventsClient]struct{})
	}
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	return true
}

func (h *eventsHub) unregister(c *eventsClient) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
	c.close()
}

                                                                    
func (h *eventsHub) handleWS(w http.ResponseWriter, r *http.Request) {
	                                                                     
	                                                                             
	requireExplorerServiceToken(h.handleAuthenticatedWS)(w, r)
}

func (h *eventsHub) handleAuthenticatedWS(w http.ResponseWriter, r *http.Request) {
	if !h.reserveSlot() {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "event stream capacity reached", http.StatusServiceUnavailable)
		return
	}
	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		h.releaseSlot()
		return
	}
	c := &eventsClient{
		conn: conn,
		send: make(chan []byte, eventsClientSendBuf),
		done: make(chan struct{}),
	}
	if !h.commitClient(c) {
		return
	}
	go h.writePump(c)
	go h.readPump(c)
}

func (h *eventsHub) readPump(c *eventsClient) {
	defer h.unregister(c)
	c.conn.SetReadLimit(1024)
	c.conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	c.conn.SetPongHandler(func(string) error {
		c.conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})
	for {
		if _, _, err := c.conn.ReadMessage(); err != nil {
			return
		}
	}
}

func (h *eventsHub) writePump(c *eventsClient) {
	ticker := time.NewTicker(30 * time.Second)
	                                                                      
	                                                        
	var marketTick <-chan time.Time
	var last uint64
	if h.marketRevision != nil {
		changes := time.NewTicker(80 * time.Millisecond)
		defer changes.Stop()
		marketTick = changes.C
	}
	defer func() {
		ticker.Stop()
		h.unregister(c)
	}()
	for {
		select {
		case <-c.done:
			_ = c.conn.WriteMessage(websocket.CloseMessage, nil)
			return
		case msg := <-c.send:
			c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-marketTick:
			seq := h.marketRevision()
			if seq != last {
				last = seq
				c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if err := c.conn.WriteJSON(eventsStreamMsg{Type: queryevents.MarketPreviewEvent}); err != nil {
					return
				}
			}
		case <-ticker.C:
			c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

                                                                         
func (h *eventsHub) closeAll() {
	h.mu.Lock()
	h.closed = true
	clients := make([]*eventsClient, 0, len(h.clients))
	for c := range h.clients {
		clients = append(clients, c)
	}
	clear(h.clients)
	h.mu.Unlock()
	for _, c := range clients {
		c.close()
	}
	logs.Info("[EventsStream] all subscribers closed")
}
