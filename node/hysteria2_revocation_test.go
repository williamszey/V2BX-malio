package node

import (
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/InazumaV/V2bX/api/panel"
	"github.com/InazumaV/V2bX/conf"
	"github.com/InazumaV/V2bX/core/hy2"
	"github.com/InazumaV/V2bX/limiter"
	"github.com/apernet/hysteria/core/v2/client"
	hyerrors "github.com/apernet/hysteria/core/v2/errors"
	"github.com/apernet/hysteria/extras/v2/obfs"
	"github.com/stretchr/testify/require"
)

type revocationTestConnFactory struct {
	obfuscator obfs.Obfuscator
}

func (f revocationTestConnFactory) New(_ net.Addr) (net.PacketConn, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return nil, err
	}
	return obfs.WrapPacketConn(conn, f.obfuscator), nil
}

func TestHysteria2PanelRevocation(t *testing.T) {
	const revokedAuth = "b42c9a48-3730-4a80-9d49-c37340000001"
	const retainedAuth = "b42c9a48-3730-4a80-9d49-c37340000002"
	const deadline = 2 * time.Second
	const obfsPassword = "local-revocation-test"

	// Reserve a usable port for the local Hysteria2 listener.
	portProbe, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	address := portProbe.LocalAddr().(*net.UDPAddr)
	require.NoError(t, portProbe.Close())

	initial := []panel.SSPanelUserData{{Id: 1, Uuid: revokedAuth}, {Id: 2, Uuid: retainedAuth}}
	changedLimit := []panel.SSPanelUserData{{Id: 1, Uuid: revokedAuth}, {Id: 2, Uuid: retainedAuth, NodeSpeedLimit: 10}}
	var phase atomic.Int32
	panelServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/mod_mu/nodes/13/info":
			if r.Header.Get("If-None-Match") == "node13" {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", "node13")
			_ = json.NewEncoder(w).Encode(panel.SSPanelNodeResponse{
				Ret: 1, Data: panel.SSPanelNodeData{Sort: 17, Server: fmt.Sprintf("localhost;port=%d&obfs=salamander&obfs_password=%s", address.Port, obfsPassword)},
			})
		case "/mod_mu/users":
			var users []panel.SSPanelUserData
			switch phase.Load() {
			case 0:
				if r.Header.Get("If-None-Match") == "initial" {
					w.WriteHeader(http.StatusNotModified)
					return
				}
				w.Header().Set("ETag", "initial")
				users = initial
			case 1:
				users = changedLimit
			case 2:
				users = changedLimit[1:]
			case 3:
				users = []panel.SSPanelUserData{}
			}
			_ = json.NewEncoder(w).Encode(panel.SSPanelUserResponse{Ret: 1, Data: users})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(panelServer.Close)

	echo, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = echo.Close() })
	go func() {
		for {
			conn, err := echo.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()

	limiter.Init()
	core, err := hy2.New(&conf.CoreConfig{Type: "hysteria2", Hysteria2Config: conf.NewHysteria2Config()})
	require.NoError(t, err)
	api, err := panel.New(&conf.ApiConfig{APIHost: panelServer.URL, Key: "test-only", NodeType: "hysteria2", NodeID: 13})
	require.NoError(t, err)
	certDir := t.TempDir()
	options := &conf.Options{Core: "hysteria2", ListenIP: "127.0.0.1", LegacyTrafficReporting: true,
		CertConfig: &conf.CertConfig{CertMode: "self", CertDomain: "localhost",
			CertFile: filepath.Join(certDir, "cert.pem"), KeyFile: filepath.Join(certDir, "key.pem")}}
	controller := NewController(core, api, options)
	require.NoError(t, controller.Start())
	t.Cleanup(func() { require.NoError(t, controller.Close()) })

	pem, err := os.ReadFile(options.CertConfig.CertFile)
	require.NoError(t, err)
	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(pem))
	obfuscator, err := obfs.NewSalamanderObfuscator([]byte(obfsPassword))
	require.NoError(t, err)
	dial := func(auth string) (client.Client, error) {
		c, _, err := client.NewClient(&client.Config{ServerAddr: address, Auth: auth, ConnFactory: revocationTestConnFactory{obfuscator},
			TLSConfig: client.TLSConfig{ServerName: "localhost", RootCAs: roots}})
		return c, err
	}
	open := func(auth string) client.Client {
		t.Helper()
		c, err := dial(auth)
		require.NoError(t, err)
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	openStream := func(c client.Client) net.Conn {
		t.Helper()
		conn, err := c.TCP(echo.Addr().String())
		require.NoError(t, err)
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	roundTrip := func(conn net.Conn) {
		t.Helper()
		require.NoError(t, conn.SetDeadline(time.Now().Add(deadline)))
		const message = "payload"
		_, err := io.WriteString(conn, message)
		require.NoError(t, err)
		buf := make([]byte, len(message))
		_, err = io.ReadFull(conn, buf)
		require.NoError(t, err)
		require.Equal(t, message, string(buf))
	}
	closed := func(conn net.Conn) {
		t.Helper()
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(deadline)))
		_, err := conn.Read(make([]byte, 1))
		require.Error(t, err)
		var timeout net.Error
		require.False(t, errors.As(err, &timeout) && timeout.Timeout(), "connection was not actively closed: %v", err)
	}
	rejected := func(auth string) {
		t.Helper()
		c, err := dial(auth)
		if c != nil {
			_ = c.Close()
		}
		require.ErrorAs(t, err, new(hyerrors.AuthError))
	}

	revoked := open(revokedAuth)
	oldStream := openStream(revoked)
	idle := open(revokedAuth)
	idleUDP, err := idle.UDP()
	require.NoError(t, err)
	idleClosed := make(chan error, 1)
	go func() {
		_, _, err := idleUDP.Receive()
		idleClosed <- err
	}()
	retained := open(retainedAuth)
	otherStream := openStream(retained)
	roundTrip(oldStream)
	roundTrip(otherStream)

	// A 304 and a policy-only change must keep both already-authenticated sessions.
	require.NoError(t, controller.nodeInfoMonitor())
	phase.Store(1)
	require.NoError(t, controller.nodeInfoMonitor())
	roundTrip(oldStream)
	roundTrip(otherStream)

	phase.Store(2)
	cutoff := time.Now()
	require.NoError(t, controller.nodeInfoMonitor())
	closed(oldStream)
	select {
	case err := <-idleClosed:
		require.ErrorIs(t, err, io.EOF)
	case <-time.After(deadline):
		t.Fatal("revoked idle QUIC connection stayed open")
	}
	t.Logf("existing TCP stream and idle QUIC session closed after %s", time.Since(cutoff))
	newStream, err := revoked.TCP(echo.Addr().String())
	if newStream != nil {
		_ = newStream.Close()
	}
	require.Error(t, err)
	_ = revoked.Close()
	rejected(revokedAuth)
	roundTrip(otherStream)

	// A successful empty response must also close the last remaining user's session.
	phase.Store(3)
	require.NoError(t, controller.nodeInfoMonitor())
	closed(otherStream)
	rejected(retainedAuth)
}
