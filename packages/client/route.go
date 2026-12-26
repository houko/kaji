package client

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

type routeFrame struct {
	typ  websocket.MessageType
	data []byte
}

// RouteTransport is a relay.Transport whose frames travel through another daemon's routed session to one of its connected hosts (Paseo's "via" transport). Pass it to a new Client through Options.Dialer to talk to the destination as if connected directly.
type RouteTransport struct {
	parent  *Client
	routeID string
	in      chan routeFrame

	mu     sync.Mutex
	closed bool
	err    error
	done   chan struct{}
}

// OpenRoute opens a routed session to hostID (a connected host id, serverId or name) on this client's daemon.
func (c *Client) OpenRoute(ctx context.Context, hostID string) (*RouteTransport, error) {
	var res protocol.HostRouteOpenResponse
	if err := c.Call(ctx, protocol.MsgHubRouteOpenReq, protocol.HostRouteOpenRequest{HostID: hostID}, &res); err != nil {
		return nil, err
	}
	rt := &RouteTransport{parent: c, routeID: res.RouteID, in: make(chan routeFrame, 1024), done: make(chan struct{})}
	c.mu.Lock()
	if c.routes == nil {
		c.routes = make(map[string]*RouteTransport)
	}
	c.routes[res.RouteID] = rt
	c.mu.Unlock()
	return rt, nil
}

// RouteDialer returns an Options.Dialer that opens a fresh route to hostID through parent for every connection attempt.
func RouteDialer(parent *Client, hostID string) func(ctx context.Context) (relay.Transport, error) {
	return func(ctx context.Context) (relay.Transport, error) {
		rt, err := parent.OpenRoute(ctx, hostID)
		if err != nil {
			return nil, err
		}
		return rt, nil
	}
}

func (c *Client) takeRoutesLocked() []*RouteTransport {
	out := make([]*RouteTransport, 0, len(c.routes))
	for id, rt := range c.routes {
		out = append(out, rt)
		delete(c.routes, id)
	}
	return out
}

func failRoutes(routes []*RouteTransport, err error) {
	for _, rt := range routes {
		rt.fail(err)
	}
}

type parsedRouteFrame struct {
	routeID  []byte
	text     rawJSONStr
	binary   []byte
	isBinary bool
}

// parseFastRouteFrame scans protocol.HostRouteFrame without reflection, allowing zero-alloc route lookup
// and single-allocation payload decoding. Falls back (ok=false) on \uXXXX escapes or syntax anomalies.
func parseFastRouteFrame(data []byte) (parsedRouteFrame, bool) {
	var pf parsedRouteFrame
	i := skipJSONSpaces(data, 0)
	if i >= len(data) || data[i] != '{' {
		return pf, false
	}
	i = skipJSONSpaces(data, i+1)
	if i < len(data) && data[i] == '}' {
		return pf, skipJSONSpaces(data, i+1) == len(data)
	}
	for {
		key, next, ok := scanPlainJSONString(data, i)
		if !ok {
			return pf, false
		}
		i = skipJSONSpaces(data, next)
		if i >= len(data) || data[i] != ':' {
			return pf, false
		}
		i = skipJSONSpaces(data, i+1)
		switch string(key) {
		case "routeId":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return pf, false
			}
			pf.routeID = val
			i = vnext
		case "text":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return pf, false
			}
			pf.text = val
			i = vnext
		case "binary":
			if i+4 <= len(data) && string(data[i:i+4]) == "null" {
				pf.binary = nil
				i += 4
			} else {
				val, vnext, vok := scanPlainJSONString(data, i)
				if !vok {
					return pf, false
				}
				pf.binary = val
				i = vnext
			}
		case "isBinary":
			v, vnext, vok := scanFastBool(data, i)
			if !vok {
				return pf, false
			}
			pf.isBinary = v
			i = vnext
		default:
			end, vok := skipJSONValue(data, i)
			if !vok {
				return pf, false
			}
			i = end
		}
		i = skipJSONSpaces(data, i)
		if i >= len(data) {
			return pf, false
		}
		if data[i] == ',' {
			i = skipJSONSpaces(data, i+1)
			continue
		}
		if data[i] == '}' {
			return pf, skipJSONSpaces(data, i+1) == len(data)
		}
		return pf, false
	}
}

func decodeFastJSONStringToBytes(s rawJSONStr) []byte {
	if len(s.raw) == 0 {
		return nil
	}
	if !s.escaped {
		out := make([]byte, len(s.raw))
		copy(out, s.raw)
		return out
	}
	out := make([]byte, len(s.raw))
	w := 0
	src := s.raw
	for i := 0; i < len(src); i++ {
		c := src[i]
		if c != '\\' {
			out[w] = c
			w++
			continue
		}
		i++
		switch src[i] {
		case '"', '\\', '/':
			out[w] = src[i]
		case 'b':
			out[w] = '\b'
		case 'f':
			out[w] = '\f'
		case 'n':
			out[w] = '\n'
		case 'r':
			out[w] = '\r'
		case 't':
			out[w] = '\t'
		}
		w++
	}
	return out[:w]
}

func (c *Client) dispatchRoute(sm protocol.SessionMessage) {
	if sm.Type == protocol.MsgHubRouteClosed {
		var req protocol.HostRouteCloseRequest
		if json.Unmarshal(sm.Data, &req) != nil {
			return
		}
		c.mu.Lock()
		rt := c.routes[req.RouteID]
		delete(c.routes, req.RouteID)
		c.mu.Unlock()
		if rt != nil {
			msg := req.Reason
			if msg == "" {
				msg = "route closed"
			}
			rt.fail(errors.New(msg))
		}
		return
	}
	if pf, ok := parseFastRouteFrame(sm.Data); ok {
		c.mu.RLock()
		rt := c.routes[string(pf.routeID)]
		c.mu.RUnlock()
		if rt == nil {
			return
		}
		var fr routeFrame
		if pf.isBinary {
			var bin []byte
			if len(pf.binary) > 0 {
				decLen := base64.StdEncoding.DecodedLen(len(pf.binary))
				if len(pf.binary) >= 1 && pf.binary[len(pf.binary)-1] == '=' {
					decLen--
					if len(pf.binary) >= 2 && pf.binary[len(pf.binary)-2] == '=' {
						decLen--
					}
				}
				buf := make([]byte, decLen)
				n, err := base64.StdEncoding.Decode(buf, pf.binary)
				if err != nil {
					goto fallback
				}
				bin = buf[:n]
			}
			fr = routeFrame{typ: websocket.MessageBinary, data: bin}
		} else {
			fr = routeFrame{typ: websocket.MessageText, data: decodeFastJSONStringToBytes(pf.text)}
		}
		select {
		case rt.in <- fr:
		case <-rt.done:
		}
		return
	}
fallback:
	var f protocol.HostRouteFrame
	if json.Unmarshal(sm.Data, &f) != nil {
		return
	}
	c.mu.RLock()
	rt := c.routes[f.RouteID]
	c.mu.RUnlock()
	if rt == nil {
		return
	}
	fr := routeFrame{typ: websocket.MessageText, data: []byte(f.Text)}
	if f.IsBin {
		fr = routeFrame{typ: websocket.MessageBinary, data: f.Binary}
	}
	select {
	case rt.in <- fr:
	case <-rt.done:
	}
}

func (rt *RouteTransport) fail(err error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.closed {
		return
	}
	rt.closed = true
	rt.err = err
	close(rt.done)
}

// ID returns the daemon-assigned route id.
func (rt *RouteTransport) ID() string { return rt.routeID }

func (rt *RouteTransport) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	select {
	case f := <-rt.in:
		return f.typ, f.data, nil
	default:
	}
	select {
	case f := <-rt.in:
		return f.typ, f.data, nil
	case <-rt.done:
		rt.mu.Lock()
		err := rt.err
		rt.mu.Unlock()
		return 0, nil, err
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
}

func encodeRouteFrame(routeID string, typ websocket.MessageType, data []byte) ([]byte, error) {
	pe := encodeBufPool.Get().(*pooledClientEncoder)
	pe.buf.Reset()
	pe.buf.WriteString(`{"type":"session","payload":{"type":"`)
	pe.buf.WriteString(protocol.MsgHubRouteFrame)
	pe.buf.WriteString(`","data":{"routeId":`)
	if err := pe.writeJSONString(routeID); err != nil {
		if pe.buf.Cap() <= 64<<10 {
			encodeBufPool.Put(pe)
		}
		return nil, err
	}
	if typ == websocket.MessageBinary {
		if len(data) > 0 {
			pe.buf.WriteString(`,"binary":"`)
			encLen := base64.StdEncoding.EncodedLen(len(data))
			pe.buf.Grow(encLen + 20)
			dst := pe.buf.AvailableBuffer()[:encLen]
			base64.StdEncoding.Encode(dst, data)
			pe.buf.Write(dst)
			pe.buf.WriteByte('"')
		}
		pe.buf.WriteString(`,"isBinary":true}}}`)
	} else {
		if len(data) > 0 {
			pe.buf.WriteString(`,"text":`)
			if err := pe.writeJSONBytesAsString(data); err != nil {
				if pe.buf.Cap() <= 64<<10 {
					encodeBufPool.Put(pe)
				}
				return nil, err
			}
		}
		pe.buf.WriteString(`}}}`)
	}
	out := make([]byte, pe.buf.Len())
	copy(out, pe.buf.Bytes())
	if pe.buf.Cap() <= 64<<10 {
		encodeBufPool.Put(pe)
	}
	return out, nil
}

func (rt *RouteTransport) Write(ctx context.Context, typ websocket.MessageType, data []byte) error {
	rt.mu.Lock()
	closed, err := rt.closed, rt.err
	rt.mu.Unlock()
	if closed {
		return err
	}
	// Frames are fire-and-forget session messages (no request id); a failed write comes back as hub.route.closed.
	envBytes, err := encodeRouteFrame(rt.routeID, typ, data)
	if err != nil {
		return err
	}
	return rt.parent.writeRaw(ctx, websocket.MessageText, envBytes)
}

func (rt *RouteTransport) Close(code websocket.StatusCode, reason string) error {
	rt.mu.Lock()
	wasClosed := rt.closed
	rt.mu.Unlock()
	rt.fail(errors.New("route closed"))
	rt.parent.mu.Lock()
	delete(rt.parent.routes, rt.routeID)
	rt.parent.mu.Unlock()
	if wasClosed {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return rt.parent.Call(ctx, protocol.MsgHubRouteCloseReq, protocol.HostRouteCloseRequest{RouteID: rt.routeID, Reason: reason}, nil)
}
