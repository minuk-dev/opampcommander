package opamp_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/open-telemetry/opamp-go/protobufs"
	opamptypes "github.com/open-telemetry/opamp-go/server/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
	"google.golang.org/protobuf/proto"

	"github.com/minuk-dev/opampcommander/pkg/apiserver/adapter/primary/http/v1/opamp"
	"github.com/minuk-dev/opampcommander/pkg/apiserver/application/port"
	"github.com/minuk-dev/opampcommander/pkg/testutil"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	goleak.VerifyTestMain(m)
}

// spyUsecase is a no-op OpAMPUsecase that records OnConnectedWithType calls. A plain spy is
// used instead of testify so the opamp-go server can drive callbacks freely during Handle
// without tripping strict expectations.
type spyUsecase struct {
	onConnectedWithTypeCalls int
	lastIsWebSocket          bool
	onMessageCalls           int
	rejectClientCertificate  bool
	certificateScope         port.AgentRuntimeScope
}

func (s *spyUsecase) AuthorizeClientCertificate(ctx context.Context, _ uuid.UUID, _ []byte) bool {
	s.certificateScope = port.AgentRuntimeScopeFromContext(ctx)

	return !s.rejectClientCertificate
}

func (s *spyUsecase) OnConnected(_ context.Context, _ opamptypes.Connection) {}

func (s *spyUsecase) OnConnectedWithType(_ context.Context, _ opamptypes.Connection, isWebSocket bool) {
	s.onConnectedWithTypeCalls++
	s.lastIsWebSocket = isWebSocket
}

func (s *spyUsecase) OnMessage(
	_ context.Context, _ opamptypes.Connection, _ *protobufs.AgentToServer,
) *protobufs.ServerToAgent {
	s.onMessageCalls++

	return nil
}

func TestController_ClientCertificateIdentity(t *testing.T) {
	t.Parallel()

	spy := &spyUsecase{}
	controller := opamp.NewController(spy, slog.Default(), 0, false)
	controller.RequireClientCertificate = true
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/opamp", nil)
	assert.False(t, controller.OnConnecting(req).Accept)

	uid := uuid.New()
	cert := &x509.Certificate{Subject: pkix.Name{CommonName: uid.String()}}
	req.TLS = &tls.ConnectionState{
		VerifiedChains: [][]*x509.Certificate{{cert}},
	}
	assert.False(t, controller.OnConnecting(req).Accept)

	req.TLS = &tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{cert},
		VerifiedChains:   [][]*x509.Certificate{{cert}},
	}
	callbacks := controller.OnConnecting(req).ConnectionCallbacks
	wrong := uuid.New()
	response := callbacks.OnMessage(t.Context(), nil, &protobufs.AgentToServer{InstanceUid: wrong[:]})
	require.NotNil(t, response.GetErrorResponse())
	assert.Equal(t, 0, spy.onMessageCalls)

	response = callbacks.OnMessage(t.Context(), nil, &protobufs.AgentToServer{InstanceUid: []byte("invalid")})
	require.NotNil(t, response.GetErrorResponse())
	assert.Equal(t, 0, spy.onMessageCalls)

	zero := uuid.Nil
	cert.Subject.CommonName = zero.String()
	response = callbacks.OnMessage(t.Context(), nil, &protobufs.AgentToServer{InstanceUid: zero[:]})
	require.NotNil(t, response.GetErrorResponse())
	assert.Equal(t, 0, spy.onMessageCalls)

	cert.Subject.CommonName = uid.String()

	spy.rejectClientCertificate = true
	response = callbacks.OnMessage(t.Context(), nil, &protobufs.AgentToServer{InstanceUid: uid[:]})
	require.NotNil(t, response.GetErrorResponse())
	assert.Equal(t, 0, spy.onMessageCalls)
	spy.rejectClientCertificate = false

	callbacks.OnMessage(t.Context(), nil, &protobufs.AgentToServer{InstanceUid: uid[:]})
	assert.Equal(t, 1, spy.onMessageCalls)
}

func TestController_RuntimeCertificateScope(t *testing.T) {
	t.Parallel()

	uid := uuid.New()
	uri, err := url.Parse("urn:opampcommander:agent:installation:collectors:namespace")
	require.NoError(t, err)

	cert := &x509.Certificate{Subject: pkix.Name{CommonName: uid.String()}, URIs: []*url.URL{uri}}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/opamp", nil)
	request.TLS = &tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}},
	}
	spy := &spyUsecase{}
	controller := opamp.NewController(spy, slog.Default(), 0, false)
	controller.RequireClientCertificate = true
	require.False(t, controller.OnConnecting(request).Accept)

	want := port.AgentRuntimeScope{InstallationUID: "installation", Namespace: "collectors", NamespaceUID: "namespace"}
	controller.VerifyAgentRuntimeScope = func(_ context.Context, scope port.AgentRuntimeScope) bool {
		return scope == want
	}
	response := controller.OnConnecting(request)
	require.True(t, response.Accept)
	response.ConnectionCallbacks.OnMessage(t.Context(), nil, &protobufs.AgentToServer{InstanceUid: uid[:]})
	require.Equal(t, want, spy.certificateScope)
	require.Equal(t, 1, spy.onMessageCalls)

	cert.URIs = append(cert.URIs, uri)

	require.Equal(t, http.StatusUnauthorized, controller.OnConnecting(request).HTTPStatusCode)

	cert.URIs = []*url.URL{{Scheme: "urn", Opaque: "opampcommander:agent:installation:collectors:old-namespace"}}

	require.Equal(t, http.StatusUnauthorized, controller.OnConnecting(request).HTTPStatusCode)
}

func (s *spyUsecase) OnConnectionClose(_ opamptypes.Connection) {}

func (s *spyUsecase) OnReadMessageError(_ opamptypes.Connection, _ int, _ []byte, _ error) {}

func (s *spyUsecase) OnMessageResponseError(_ opamptypes.Connection, _ *protobufs.ServerToAgent, _ error) {
}

func TestController_New_RoutesInfo(t *testing.T) {
	t.Parallel()

	controller := opamp.NewController(&spyUsecase{}, slog.Default(), 0, false)
	require.NotNil(t, controller)

	routes := controller.RoutesInfo()
	require.Len(t, routes, 2)

	got := make(map[string]struct{}, len(routes))
	for _, route := range routes {
		got[route.Method+" "+route.Path] = struct{}{}

		assert.NotNil(t, route.HandlerFunc)
	}

	assert.Contains(t, got, "GET /api/v1/opamp")
	assert.Contains(t, got, "POST /api/v1/opamp")
}

func TestController_OnConnecting(t *testing.T) {
	t.Parallel()

	t.Run("websocket connection is accepted and marked as websocket", func(t *testing.T) {
		t.Parallel()

		spy := &spyUsecase{}
		controller := opamp.NewController(spy, slog.Default(), 0, false)

		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/opamp", nil)
		require.NoError(t, err)
		req.Header.Set("Upgrade", "websocket")

		resp := controller.OnConnecting(req)
		assert.True(t, resp.Accept)
		assert.Equal(t, http.StatusOK, resp.HTTPStatusCode)

		// Invoke the OnConnected callback to exercise the closure body.
		resp.ConnectionCallbacks.OnConnected(t.Context(), nil)
		assert.Equal(t, 1, spy.onConnectedWithTypeCalls)
		assert.True(t, spy.lastIsWebSocket)
	})

	t.Run("plain http connection is not marked as websocket", func(t *testing.T) {
		t.Parallel()

		spy := &spyUsecase{}
		controller := opamp.NewController(spy, slog.Default(), 0, false)

		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/opamp", nil)
		require.NoError(t, err)

		resp := controller.OnConnecting(req)
		assert.True(t, resp.Accept)

		resp.ConnectionCallbacks.OnConnected(t.Context(), nil)
		assert.Equal(t, 1, spy.onConnectedWithTypeCalls)
		assert.False(t, spy.lastIsWebSocket)
	})
}

func TestController_Handle(t *testing.T) {
	t.Parallel()

	ctrlBase := testutil.NewBase(t).ForController()
	controller := opamp.NewController(&spyUsecase{}, slog.Default(), 0, false)
	ctrlBase.SetupRouter(controller)

	// A GET without a websocket upgrade is rejected by the opamp-go handler; the point is that
	// Handle delegates to the attached handler and produces a response without panicking.
	recorder := httptest.NewRecorder()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/opamp", nil)
	require.NoError(t, err)
	ctrlBase.Router.ServeHTTP(recorder, req)

	assert.NotEqual(t, http.StatusNotFound, recorder.Code)
}

func TestController_MessageSize(t *testing.T) {
	t.Parallel()

	uid := uuid.New()
	body, err := proto.Marshal(&protobufs.AgentToServer{
		InstanceUid: uid[:], CustomCapabilities: &protobufs.CustomCapabilities{},
	})
	require.NoError(t, err)

	for _, tt := range []struct {
		name   string
		limit  int64
		status int
	}{
		{"default", 0, http.StatusOK},
		{"unlimited", -1, http.StatusOK},
		{"at limit", int64(len(body)), http.StatusOK},
		{"over limit", int64(len(body) - 1), http.StatusRequestEntityTooLarge},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			for _, compressed := range []bool{false, true} {
				spy := &spyUsecase{}
				controller := opamp.NewController(spy, slog.Default(), tt.limit, compressed)
				ctrlBase := testutil.NewBase(t).ForController()
				ctrlBase.SetupRouter(controller)

				payload := body

				if compressed {
					var buf bytes.Buffer

					writer := gzip.NewWriter(&buf)
					_, err := writer.Write(body)
					require.NoError(t, err)
					require.NoError(t, writer.Close())

					payload = buf.Bytes()
				}

				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/opamp", bytes.NewReader(payload))
				serverConn, clientConn := net.Pipe()

				t.Cleanup(func() { _ = serverConn.Close(); _ = clientConn.Close() })

				req = req.WithContext(controller.ConnContext(req.Context(), serverConn))
				req.Header.Set("Content-Type", "application/x-protobuf")

				if compressed {
					req.Header.Set("Content-Encoding", "gzip")
				}

				recorder := httptest.NewRecorder()
				ctrlBase.Router.ServeHTTP(recorder, req)
				require.Equal(t, tt.status, recorder.Code, "compressed=%v", compressed)

				if tt.status == http.StatusOK {
					assert.Equal(t, 1, spy.onMessageCalls)
				} else {
					assert.Zero(t, spy.onMessageCalls)
				}
			}
		})
	}
}
