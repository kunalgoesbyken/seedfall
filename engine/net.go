package engine

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	codeAgain   = -1
	codeEOF     = -2
	codeReset   = -3
	codeRefused = -4
	codeInUse   = -5
	codeBadFD   = -6
	codeNoDest  = -7
	codePipe    = -8

	shutRead  = 1
	shutWrite = 2

	ephemeralFirst = 49152
	ephemeralLast  = 65535

	dialPending = 1 << 30

	lostDialAbandoned = "the dial gave up before the handshake finished"
)

type chunkKind int

const (
	chunkData chunkKind = iota
	chunkEOF
	chunkReset
)

type transit struct {
	free int64
	hold int64
	tail int64
}

func (t transit) arrival(healed int64) int64 {
	if t.hold == 0 {
		return t.free
	}
	return max(t.free, min(t.hold, healed)+t.tail)
}

func (t *transit) release(now int64) int64 {
	t.hold = min(t.hold, now)
	return t.arrival(now)
}

type chunk struct {
	transit
	at   int64
	kind chunkKind
	data []byte
	sent int64
	msg  int
	seen bool
}

type endpoint struct {
	id       int32
	conn     int32
	connMsg  int
	owner    *instance
	peer     *endpoint
	local    string
	remote   string
	inbox    []chunk
	lastSent int64
	acceptAt int64
	syn      transit
	gone     bool
	rdShut   bool
	wrShut   bool
	rstSeen  bool
	dialing  bool
}

type listener struct {
	id      int32
	owner   *instance
	key     string
	backlog []*endpoint
}

type network struct {
	w         *world
	nextID    int32
	listeners map[string]*listener
	udp       map[string]*udpSocket
	handles   map[int32]any
	names     map[string]string
	ports     map[string]int
	hosts     []byte
	errno     uint64
}

func newNetwork(w *world) *network {
	n := &network{w: w, listeners: map[string]*listener{}, udp: map[string]*udpSocket{}, handles: map[int32]any{}, names: map[string]string{}, ports: map[string]int{}}
	n.hosts = []byte("127.0.0.1 localhost\n")
	for i, s := range w.cfg.all() {
		ip := fmt.Sprintf("10.77.%d.%d", (i+1)/256, (i+1)%256)
		n.names[ip] = s.Name
		n.hosts = fmt.Appendf(n.hosts, "%s %s\n", ip, s.Name)
	}
	return n
}

func (n *network) resolve(inst *instance, host string) string {
	host = strings.Trim(host, "[]")
	switch host {
	case "", "localhost", "127.0.0.1", "::1", "0.0.0.0", "::":
		return inst.node.name()
	}
	if name, ok := n.names[host]; ok {
		return name
	}
	return host
}

func (n *network) alloc() int32 {
	n.nextID++
	return n.nextID
}

func splitHostPort(addr string) (string, string) {
	i := strings.LastIndexByte(addr, ':')
	if i < 0 {
		return addr, ""
	}
	return addr[:i], addr[i+1:]
}

func (n *network) tcpTaken(key string) bool {
	_, taken := n.listeners[key]
	return taken
}

func (n *network) bind(inst *instance, addr string, taken func(string) bool) (string, int32) {
	host, port := splitHostPort(addr)
	self := inst.node.name()
	if n.resolve(inst, host) != self {
		return "", codeRefused
	}
	if port == "" || port == "0" {
		return n.ephemeral(self, taken)
	}
	key := self + ":" + port
	if taken(key) {
		return "", codeInUse
	}
	return key, 0
}

func (n *network) ephemeral(node string, taken func(string) bool) (string, int32) {
	span := ephemeralLast - ephemeralFirst + 1
	for range span {
		port := ephemeralFirst + n.ports[node]
		n.ports[node] = (n.ports[node] + 1) % span
		if key := node + ":" + strconv.Itoa(port); !taken(key) {
			return key, 0
		}
	}
	return "", codeInUse
}

func (n *network) listen(inst *instance, addr string) int32 {
	key, code := n.bind(inst, addr, n.tcpTaken)
	if code < 0 {
		return code
	}
	l := &listener{id: n.alloc(), owner: inst, key: key}
	n.listeners[key] = l
	n.handles[l.id] = l
	return l.id
}

func (n *network) dial(inst *instance, addr string) int32 {
	target := n.target(inst, addr)
	host, _ := splitHostPort(target)
	l, ok := n.listeners[target]
	from := inst.node.name()
	if !ok || n.w.cut(from, host) {
		n.w.netLine(inst, "net %s dials %s, refused", inst.label, addr)
		return codeRefused
	}
	local, code := n.ephemeral(from, n.tcpTaken)
	if code < 0 {
		return code
	}
	there := n.w.link(from, host)
	syn := n.transit(from, host, max(there.held, n.w.link(host, from).held), there.delay)
	acceptAt := syn.arrival(never)
	client := &endpoint{id: n.alloc(), owner: inst, local: local, remote: target}
	client.conn = client.id
	server := &endpoint{conn: client.id, owner: l.owner, peer: client, acceptAt: acceptAt, syn: syn, local: target, remote: local}
	client.peer = server
	server.connMsg = n.w.rec.message(Message{Conn: client.id, Kind: MessageConnect, From: from, To: host, FromInstance: inst.label, ToInstance: l.owner.label, Sent: time.Duration(n.w.now), Arrives: time.Duration(acceptAt), Read: unread, Held: there.held > 0})
	n.w.netLine(inst, "net %s dials %s conn %d, arrives %s", inst.label, addr, client.id, fmtTime(acceptAt))
	l.backlog = append(l.backlog, server)
	l.owner.wakeAt = min(l.owner.wakeAt, server.acceptAt)
	n.handles[client.id] = client
	return client.id
}

func (n *network) dialWait(inst *instance, addr string) int32 {
	id := n.dial(inst, addr)
	if ep, ok := n.handles[id].(*endpoint); ok && n.w.spec.ClogJamBlocksDial && ep.peer.syn.hold > 0 {
		ep.dialing = true
		return id | dialPending
	}
	return id
}

func (ep *endpoint) connecting(now int64) bool {
	return ep.dialing && ep.peer.acceptAt > now
}

func (n *network) abandonDial(ep *endpoint) {
	server := ep.peer
	if l, ok := n.listeners[server.local]; ok {
		l.backlog = slices.DeleteFunc(l.backlog, func(e *endpoint) bool { return e == server })
	}
	server.gone, ep.gone = true, true
	n.w.rec.lose(server.connMsg, lostDialAbandoned)
	n.w.netLine(ep.owner, "net %s gives up dialing %s conn %d before the handshake finished", ep.owner.label, ep.remote, ep.conn)
	delete(n.handles, ep.id)
}

func (n *network) accept(inst *instance, id int32) int32 {
	l, ok := n.handles[id].(*listener)
	if !ok || l.owner != inst {
		return codeBadFD
	}
	i := slices.IndexFunc(l.backlog, func(e *endpoint) bool { return e.acceptAt <= n.w.now })
	if i < 0 {
		return codeAgain
	}
	ep := l.backlog[i]
	l.backlog = slices.Delete(l.backlog, i, i+1)
	ep.id = n.alloc()
	n.handles[ep.id] = ep
	n.w.rec.read(ep.connMsg, n.w.now)
	n.w.netLine(inst, "net %s accepts conn %d from %s", inst.label, ep.conn, ep.peer.owner.label)
	return ep.id
}

func (n *network) target(inst *instance, addr string) string {
	host, port := splitHostPort(addr)
	return n.resolve(inst, host) + ":" + port
}

func (n *network) addr(inst *instance, id int32, peer bool) (string, bool) {
	if owner(n.handles[id]) != inst {
		return "", false
	}
	switch h := n.handles[id].(type) {
	case *listener:
		return h.key, !peer
	case *endpoint:
		if peer {
			return h.remote, true
		}
		return h.local, true
	case *udpSocket:
		if peer {
			return h.remote, true
		}
		return h.key, true
	}
	return "", false
}

func (n *network) endpoint(inst *instance, id int32) *endpoint {
	ep, ok := n.handles[id].(*endpoint)
	if !ok || ep.owner != inst {
		return nil
	}
	return ep
}

func (n *network) transit(src, dst string, held, delay int64) transit {
	t := transit{free: n.w.now + n.w.latency(src, dst) + delay}
	if held > 0 {
		t.hold, t.tail = held, n.w.latency(src, dst)+delay
	}
	return t
}

func (n *network) send(from *endpoint, kind chunkKind, data []byte) {
	to := from.peer
	src, dst := from.owner.node.name(), to.owner.node.name()
	link := n.w.link(src, dst)
	c := chunk{transit: n.transit(src, dst, link.held, link.delay), kind: kind, data: data, sent: n.w.now}
	at := max(c.arrival(never), from.lastSent)
	c.at = at
	from.lastSent = at
	m := Message{Conn: from.conn, Kind: chunkNames[kind], From: src, To: dst, FromInstance: from.owner.label, ToInstance: to.owner.label, Bytes: len(data), Sent: time.Duration(n.w.now), Arrives: time.Duration(at), Read: unread, Held: link.held > 0}
	n.deliver(to, c, m)
	if n.w.duplicates(to.owner.node, kind) {
		m.Duplicate = true
		n.deliver(to, c, m)
	}
	to.owner.wakeAt = min(to.owner.wakeAt, at)
}

func (n *network) deliver(to *endpoint, c chunk, m Message) {
	c.msg = n.w.rec.message(m)
	to.inbox = append(to.inbox, c)
	if n.w.netTrace {
		n.w.netLine(to.peer.owner, "net %s -> %s conn %d: %s, arrives %s%s", m.FromInstance, m.ToInstance, m.Conn, chunkText(c), fmtTime(c.at), deliveryNote(m))
	}
}

func chunkText(c chunk) string {
	if c.kind == chunkData {
		return fmt.Sprintf("%d bytes", len(c.data))
	}
	return chunkNames[c.kind]
}

func deliveryNote(m Message) string {
	switch {
	case m.Duplicate:
		return ", a duplicate"
	case m.Held:
		return ", held by a partition or clog"
	}
	return ""
}

func (r *recorder) rearrive(id int, at int64) {
	if r == nil || id == 0 {
		return
	}
	r.messages[id-1].Arrives = time.Duration(at)
}

func (n *network) seen(ep *endpoint, c *chunk) {
	if c.seen {
		return
	}
	c.seen = true
	n.w.rec.read(c.msg, n.w.now)
	if n.w.netTrace {
		n.w.netLine(ep.owner, "net %s <- %s conn %d: %s sent at %s", ep.owner.label, ep.peer.owner.label, ep.conn, chunkText(*c), fmtTime(c.sent))
	}
}

func (n *network) write(inst *instance, id int32, data []byte) int32 {
	ep := n.endpoint(inst, id)
	if ep == nil {
		return codeBadFD
	}
	if ep.wrShut {
		return codePipe
	}
	if n.closeArrived(ep) {
		return n.brokenWrite(ep)
	}
	if len(data) > 0 && !ep.peer.gone {
		n.send(ep, chunkData, data)
	}
	return int32(len(data))
}

func (n *network) closeArrived(ep *endpoint) bool {
	if !ep.peer.gone || len(ep.inbox) == 0 {
		return false
	}
	end := ep.inbox[len(ep.inbox)-1]
	return end.kind != chunkData && end.at <= n.w.now
}

func (n *network) brokenWrite(ep *endpoint) int32 {
	if ep.rstSeen || ep.inbox[len(ep.inbox)-1].kind == chunkEOF {
		return codePipe
	}
	ep.rstSeen = true
	return codeReset
}

func (n *network) read(inst *instance, id int32, buf []byte) int32 {
	ep := n.endpoint(inst, id)
	if ep == nil {
		return codeBadFD
	}
	if ep.rdShut {
		return codeEOF
	}
	if len(ep.inbox) == 0 || ep.inbox[0].at > n.w.now {
		return codeAgain
	}
	head := &ep.inbox[0]
	n.seen(ep, head)
	switch head.kind {
	case chunkEOF:
		return codeEOF
	case chunkReset:
		ep.rstSeen = true
		return codeReset
	}
	c := copy(buf, head.data)
	head.data = head.data[c:]
	if len(head.data) == 0 {
		ep.inbox = ep.inbox[1:]
	}
	return int32(c)
}

func (n *network) shutdown(inst *instance, id int32, how int32) int32 {
	ep := n.endpoint(inst, id)
	if ep == nil {
		return codeBadFD
	}
	if how&shutRead != 0 && !ep.rdShut {
		ep.rdShut = true
		inst.wakeAt = min(inst.wakeAt, n.w.now)
		n.w.netLine(inst, "net %s closes conn %d for reading", inst.label, ep.conn)
	}
	if how&shutWrite != 0 && !ep.wrShut {
		if !ep.gone && !ep.peer.gone {
			n.send(ep, chunkEOF, nil)
		}
		ep.wrShut = true
		n.w.netLine(inst, "net %s closes conn %d for writing", inst.label, ep.conn)
	}
	return 0
}

func (n *network) close(inst *instance, id int32) {
	switch h := n.handles[id].(type) {
	case *listener:
		if h.owner == inst {
			n.closeListener(h)
		}
	case *endpoint:
		if h.owner == inst {
			n.closeEndpoint(h, chunkEOF)
		}
	case *udpSocket:
		if h.owner == inst {
			n.closeUDP(h)
		}
	}
}

func (n *network) closeListener(l *listener) {
	for _, ep := range l.backlog {
		n.closeEndpoint(ep, chunkReset)
	}
	delete(n.listeners, l.key)
	delete(n.handles, l.id)
}

func (n *network) closeEndpoint(ep *endpoint, kind chunkKind) {
	if ep.connecting(n.w.now) {
		n.abandonDial(ep)
		return
	}
	if !ep.gone && !ep.peer.gone && (kind != chunkEOF || !ep.wrShut) {
		if kind == chunkEOF {
			n.dropLastChunk(ep)
		}
		n.send(ep, kind, nil)
	}
	ep.gone = true
	delete(n.handles, ep.id)
}

func (n *network) ids() []int32 {
	ids := make([]int32, 0, len(n.handles))
	for id := range n.handles {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (n *network) reset(inst *instance) int {
	count := 0
	for _, id := range n.ids() {
		switch h := n.handles[id].(type) {
		case *listener:
			if h.owner != inst {
				continue
			}
			h.backlog = slices.DeleteFunc(h.backlog, func(ep *endpoint) bool {
				if ep.acceptAt > n.w.now || ep.gone || ep.peer.gone {
					return false
				}
				n.closeEndpoint(ep, chunkReset)
				count++
				return true
			})
		case *endpoint:
			if h.owner != inst || h.gone || h.peer.gone || h.connecting(n.w.now) {
				continue
			}
			n.send(h, chunkReset, nil)
			h.inbox = []chunk{{at: n.w.now, kind: chunkReset}}
			h.gone, h.peer.gone = true, true
			inst.wakeAt = min(inst.wakeAt, n.w.now)
			count++
		}
	}
	return count
}

func (n *network) drop(inst *instance) {
	for _, id := range n.ids() {
		switch h := n.handles[id].(type) {
		case *listener:
			if h.owner == inst {
				n.closeListener(h)
			}
		case *endpoint:
			if h.owner == inst {
				n.closeEndpoint(h, chunkReset)
			}
		case *udpSocket:
			if h.owner == inst {
				n.closeUDP(h)
			}
		}
	}
}

func (w *world) netLine(inst *instance, format string, args ...any) {
	if w.netTrace {
		w.trace.about(w.now, instLine(inst), format, args...)
	}
}

const hostsPath = "etc/hosts"

func (n *network) hostsFile() *memFile {
	in := &inode{data: n.hosts, durable: n.hosts, mtime: epochNanos}
	return &memFile{fs: newMemFS(func() int64 { return epochNanos }), path: hostsPath, in: in}
}
