package node

import (
	"context"
	"crypto/tls"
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
	"github.com/InazumaV/V2bX/core/sing"
	"github.com/InazumaV/V2bX/limiter"
	anytls "github.com/anytls/sing-anytls"
	vless "github.com/sagernet/sing-vmess/vless"
	"github.com/sagernet/sing/common/logger"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/stretchr/testify/require"
)

type anyTLSTransportProbe struct {
	net.Conn
	readError chan error
}

func (c *anyTLSTransportProbe) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if err != nil {
		select {
		case c.readError <- err:
		default:
		}
	}
	return n, err
}

func TestSingPanelRevocation(t *testing.T) {
	for _, test := range []struct {
		name, protocol string
		sort           int
	}{
		{"VLESS", "vless", 15},
		{"AnyTLS", "anytls", 18},
	} {
		t.Run(test.name, func(t *testing.T) {
			const expired = "b42c9a48-3730-4a80-9d49-c37340000001"
			const retained = "b42c9a48-3730-4a80-9d49-c37340000002"
			const ioTimeout = time.Second
			reserve, err := net.Listen("tcp4", "127.0.0.1:0")
			require.NoError(t, err)
			address := reserve.Addr().(*net.TCPAddr)
			require.NoError(t, reserve.Close())
			echo, err := net.Listen("tcp4", "127.0.0.1:0")
			require.NoError(t, err)
			defer echo.Close()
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
			dest := M.ParseSocksaddr(echo.Addr().String())
			users := []panel.SSPanelUserData{{Id: 1, Uuid: expired}, {Id: 2, Uuid: retained}}
			var revoked atomic.Bool
			mockPanel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/mod_mu/nodes/13/info":
					if r.Header.Get("If-None-Match") == "node" {
						w.WriteHeader(http.StatusNotModified)
						return
					}
					w.Header().Set("ETag", "node")
					_ = json.NewEncoder(w).Encode(panel.SSPanelNodeResponse{Ret: 1, Data: panel.SSPanelNodeData{Sort: test.sort, Server: fmt.Sprintf("localhost;port=%d", address.Port)}})
				case "/mod_mu/users":
					current, etag := users, "both"
					if revoked.Load() {
						current, etag = users[1:], "retained"
					}
					if r.Header.Get("If-None-Match") == etag {
						w.WriteHeader(http.StatusNotModified)
						return
					}
					w.Header().Set("ETag", etag)
					_ = json.NewEncoder(w).Encode(panel.SSPanelUserResponse{Ret: 1, Data: current})
				default:
					_, _ = io.WriteString(w, `{"ret":1,"data":[]}`)
				}
			}))
			defer mockPanel.Close()
			limiter.Init()
			core, err := sing.New(&conf.CoreConfig{Type: "sing", SingConfig: conf.NewSingConfig()})
			require.NoError(t, err)
			require.NoError(t, core.Start())
			defer core.Close()
			api, err := panel.New(&conf.ApiConfig{APIHost: mockPanel.URL, Key: "test-only", NodeType: test.protocol, NodeID: 13})
			require.NoError(t, err)
			certDir := t.TempDir()
			options := &conf.Options{Core: "sing", ListenIP: "127.0.0.1", LegacyTrafficReporting: true,
				SingOptions: conf.NewSingOptions(),
				CertConfig:  &conf.CertConfig{CertMode: "self", CertDomain: "localhost", CertFile: filepath.Join(certDir, "cert.pem"), KeyFile: filepath.Join(certDir, "key.pem")}}
			controller := NewController(core, api, options)
			require.NoError(t, controller.Start())
			defer controller.Close()

			var tlsConfig *tls.Config
			if test.protocol == "anytls" {
				pem, err := os.ReadFile(options.CertConfig.CertFile)
				require.NoError(t, err)
				pool := x509.NewCertPool()
				require.True(t, pool.AppendCertsFromPEM(pem))
				tlsConfig = &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS12}
			}
			newAnyTLSClient := func(user string, readError chan error) *anytls.Client {
				t.Helper()
				client, err := anytls.NewClient(context.Background(), anytls.ClientConfig{
					Password: user, Logger: logger.NOP(),
					DialOut: func(ctx context.Context) (net.Conn, error) {
						dial := &tls.Dialer{Config: tlsConfig}
						conn, err := dial.DialContext(ctx, "tcp", address.String())
						if err != nil || readError == nil {
							return conn, err
						}
						return &anyTLSTransportProbe{Conn: conn, readError: readError}, nil
					},
				})
				require.NoError(t, err)
				t.Cleanup(func() { _ = client.Close() })
				return client
			}
			open := func(user string) (net.Conn, func(), error) {
				ctx, cancel := context.WithTimeout(context.Background(), ioTimeout)
				defer cancel()
				if test.protocol == "anytls" {
					c := newAnyTLSClient(user, nil)
					conn, err := c.CreateProxy(ctx, dest)
					return conn, func() { _ = c.Close() }, err
				}

				raw, err := (&net.Dialer{}).DialContext(ctx, "tcp", address.String())
				if err != nil {
					return nil, func() {}, err
				}
				c, err := vless.NewClient(user, "", logger.NOP())
				if err != nil {
					raw.Close()
					return nil, func() {}, err
				}
				conn, err := c.DialConn(raw, dest)
				return conn, func() { _ = raw.Close() }, err
			}
			exchange := func(conn net.Conn) error {
				if err := conn.SetDeadline(time.Now().Add(ioTimeout)); err != nil {
					return err
				}
				const payload = "expiry probe"
				if _, err := io.WriteString(conn, payload); err != nil {
					return err
				}
				reply := make([]byte, len(payload))
				if _, err := io.ReadFull(conn, reply); err != nil {
					return err
				}
				if string(reply) != payload {
					return fmt.Errorf("unexpected echo")
				}
				return nil
			}
			attempt := func(user string) error {
				conn, closeSession, err := open(user)
				defer closeSession()
				if err != nil {
					return err
				}
				defer conn.Close()
				return exchange(conn)
			}
			establish := func(user string) net.Conn {
				t.Helper()
				conn, closeSession, err := open(user)
				t.Cleanup(closeSession)
				require.NoError(t, err)
				t.Cleanup(func() { _ = conn.Close() })
				require.NoError(t, exchange(conn))
				return conn
			}
			assertClosed := func(conn net.Conn) {
				t.Helper()
				err := conn.SetReadDeadline(time.Now().Add(ioTimeout))
				if errors.Is(err, io.ErrClosedPipe) || errors.Is(err, net.ErrClosed) {
					return
				}
				require.NoError(t, err)
				_, err = conn.Read(make([]byte, 1))
				require.Error(t, err)
				var timeout net.Error
				require.False(t, errors.As(err, &timeout) && timeout.Timeout(), "connection remained open: %v", err)
			}

			active := establish(expired)
			quiet := establish(expired)
			other := establish(retained)
			var idleTransport chan error
			if test.protocol == "anytls" {
				idleTransport = make(chan error, 1)
				idleClient := newAnyTLSClient(expired, idleTransport)
				idleStream, err := idleClient.CreateProxy(context.Background(), dest)
				require.NoError(t, err)
				require.NoError(t, exchange(idleStream))
				require.NoError(t, idleStream.Close())
				select {
				case err := <-idleTransport:
					t.Fatalf("AnyTLS transport closed before revocation: %v", err)
				default:
				}
			}
			require.NoError(t, exchange(active))
			require.NoError(t, controller.nodeInfoMonitor())
			require.NoError(t, exchange(active), "304 must preserve existing connections")

			revoked.Store(true)
			start := time.Now()
			require.NoError(t, controller.nodeInfoMonitor())
			require.Len(t, controller.userList, 1)
			require.Equal(t, retained, controller.userList[0].Uuid)
			assertClosed(active)
			assertClosed(quiet)
			if idleTransport != nil {
				select {
				case err := <-idleTransport:
					require.Error(t, err)
					var timeout net.Error
					require.False(t, errors.As(err, &timeout) && timeout.Timeout())
				case <-time.After(ioTimeout):
					t.Fatal("authenticated AnyTLS transport stayed open with no streams")
				}
			}
			t.Logf("revoked transports closed within %s of starting sync", time.Since(start))
			require.Error(t, exchange(active))
			require.Error(t, attempt(expired), "revoked credential must fail on a fresh transport")
			require.NoError(t, exchange(other), "existing connection for unaffected user")
			require.NoError(t, attempt(retained), "fresh connection for unaffected user")
		})
	}
}
