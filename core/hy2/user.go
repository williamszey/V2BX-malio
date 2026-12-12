package hy2

import (
	"context"
	"fmt"
	"net"
	"sync"

	"github.com/InazumaV/V2bX/api/panel"
	"github.com/InazumaV/V2bX/common/counter"
	vCore "github.com/InazumaV/V2bX/core"
	"github.com/apernet/hysteria/core/v2/server"
	"github.com/apernet/quic-go"
)

var _ server.ConnectionAuthenticator = (*V2bX)(nil)

type V2bX struct {
	users map[string]map[quic.Connection]struct{}
	mutex sync.Mutex
}

func (v *V2bX) Authenticate(_ net.Addr, auth string, _ uint64) (bool, string) {
	v.mutex.Lock()
	defer v.mutex.Unlock()
	if _, exists := v.users[auth]; !exists {
		return false, ""
	}
	return true, auth
}

func (v *V2bX) AuthenticateConnection(conn quic.Connection, auth string, _ uint64) (bool, string) {
	v.mutex.Lock()
	defer v.mutex.Unlock()
	connections, allowed := v.users[auth]
	if !allowed {
		return false, ""
	}
	connections[conn] = struct{}{}
	context.AfterFunc(conn.Context(), func() {
		v.mutex.Lock()
		delete(v.users[auth], conn)
		v.mutex.Unlock()
	})
	return true, auth
}

func (h *Hysteria2) AddUsers(p *vCore.AddUsersParams) (int, error) {
	node := h.node(p.Tag)
	if node == nil {
		return 0, fmt.Errorf("hysteria2 node %q not found", p.Tag)
	}
	node.auth.mutex.Lock()
	defer node.auth.mutex.Unlock()
	for _, user := range p.Users {
		if _, exists := node.auth.users[user.Uuid]; !exists {
			node.auth.users[user.Uuid] = make(map[quic.Connection]struct{})
		}
	}
	return len(p.Users), nil
}

func (h *Hysteria2) DelUsers(users []panel.UserInfo, tag string, _ *panel.NodeInfo) error {
	node := h.node(tag)
	if node == nil {
		return fmt.Errorf("hysteria2 node %q not found", tag)
	}
	auth := node.auth
	auth.mutex.Lock()
	var revoked []quic.Connection
	for _, user := range users {
		for conn := range auth.users[user.Uuid] {
			revoked = append(revoked, conn)
		}
		delete(auth.users, user.Uuid)
	}
	auth.mutex.Unlock()

	// Close outside the auth lock so disconnect cleanup and other users can proceed.
	for _, conn := range revoked {
		_ = conn.CloseWithError(0x100, "user authorization revoked")
	}
	return nil
}

func (h *Hysteria2) GetUserTraffic(tag string, uuid string, reset bool) (up int64, down int64) {
	node := h.node(tag)
	if node == nil {
		return 0, 0
	}
	if v, ok := node.TrafficLogger.(*HookServer).Counter.Load(tag); ok {
		c := v.(*counter.TrafficCounter)
		up = c.GetUpCount(uuid)
		down = c.GetDownCount(uuid)
		if reset {
			c.Reset(uuid)
		}
		return up, down
	}
	return 0, 0
}

func (h *Hysteria2) SnapshotUserTraffic(tag, uuid string) (int64, int64, func()) {
	if node := h.node(tag); node != nil {
		if value, ok := node.TrafficLogger.(*HookServer).Counter.Load(tag); ok {
			return value.(*counter.TrafficCounter).Snapshot(uuid)
		}
	}
	return 0, 0, func() {}
}
