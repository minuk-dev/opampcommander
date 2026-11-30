package runtime_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1 "github.com/minuk-dev/opampcommander/api/v1"
	runtimeapi "github.com/minuk-dev/opampcommander/pkg/apiserver/adapter/primary/http/runtime"
	"github.com/minuk-dev/opampcommander/pkg/apiserver/application/port"
)

type fleetReader struct {
	list func(port.AgentRuntimeScope, port.AgentRuntimeQuery) []v1.RuntimeAgent
	get  func(port.AgentRuntimeScope, uuid.UUID) (v1.RuntimeAgent, error)
}

func (r *fleetReader) List(
	_ context.Context, scope port.AgentRuntimeScope, query port.AgentRuntimeQuery,
) ([]v1.RuntimeAgent, error) {
	return r.list(scope, query), nil
}

func (r *fleetReader) Get(_ context.Context, scope port.AgentRuntimeScope, uid uuid.UUID) (v1.RuntimeAgent, error) {
	return r.get(scope, uid)
}

func TestFleetRead(t *testing.T) {
	t.Parallel()

	const (
		path = "/api/runtime/v1/namespaces/tenant/agents"
		pins = "?installationUID=installation-uid&namespaceUID=namespace-uid"
	)

	config, client := fixture()
	controller, err := runtimeapi.NewController(config, client, nil)
	require.NoError(t, err)

	scope := port.AgentRuntimeScope{
		Namespace: "tenant", InstallationUID: "installation-uid", NamespaceUID: "namespace-uid",
	}
	first := v1.RuntimeAgent{}
	first.Metadata.InstanceUID = uuid.MustParse("abcd0000-0000-4000-8000-000000000001")
	first.Metadata.Namespace = scope.Namespace
	first.Metadata.InstallationUID = scope.InstallationUID
	first.Metadata.NamespaceUID = scope.NamespaceUID
	second := first
	second.Metadata.InstanceUID = uuid.MustParse("abcd0000-0000-4000-8000-000000000002")

	reader := &fleetReader{}
	controller.SetAgentRuntimeReader(reader)

	engine := gin.New()
	controller.Register(engine)

	request := func(target string, status int) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil))
		require.Equal(t, status, response.Code, response.Body.String())
		require.Equal(t, "no-store", response.Header().Get("Cache-Control"))

		return response
	}

	request(path, http.StatusBadRequest)
	request(path+pins+"&namespaceUID=duplicate", http.StatusBadRequest)
	request(path+"?installationUID=installation-uid&namespaceUID=previous", http.StatusForbidden)
	request(path+pins+"&q="+url.QueryEscape("not a UID"), http.StatusBadRequest)
	request(path+pins+"&continue="+url.QueryEscape("not a cursor"), http.StatusBadRequest)

	reader.list = func(got port.AgentRuntimeScope, query port.AgentRuntimeQuery) []v1.RuntimeAgent {
		require.Equal(t, scope, got)
		require.Equal(t, port.AgentRuntimeQuery{Limit: 2, After: "", Prefix: "abcd", ConnectedOnly: true}, query)

		return []v1.RuntimeAgent{first, second}
	}

	var page v1.ListResponse[v1.RuntimeAgent]

	filters := pins + "&limit=1&q=ABCD&connected=true"
	require.NoError(t, json.Unmarshal(request(path+filters, http.StatusOK).Body.Bytes(), &page))
	require.Equal(t, []v1.RuntimeAgent{first}, page.Items)
	require.NotEmpty(t, page.Metadata.Continue)

	cursor := "&continue=" + url.QueryEscape(page.Metadata.Continue)
	request(path+pins+"&q=abcd"+cursor, http.StatusBadRequest)

	reader.list = func(got port.AgentRuntimeScope, query port.AgentRuntimeQuery) []v1.RuntimeAgent {
		require.Equal(t, scope, got)
		require.Equal(t, first.Metadata.InstanceUID.String(), query.After)

		return []v1.RuntimeAgent{second}
	}

	require.NoError(t, json.Unmarshal(request(path+filters+cursor, http.StatusOK).Body.Bytes(), &page))
	require.Equal(t, []v1.RuntimeAgent{second}, page.Items)
	require.Empty(t, page.Metadata.Continue)

	detail := path + "/" + first.Metadata.InstanceUID.String() + pins
	reader.get = func(got port.AgentRuntimeScope, uid uuid.UUID) (v1.RuntimeAgent, error) {
		require.Equal(t, scope, got)
		require.Equal(t, first.Metadata.InstanceUID, uid)

		return first, nil
	}

	request(detail, http.StatusOK)

	reader.get = func(port.AgentRuntimeScope, uuid.UUID) (v1.RuntimeAgent, error) {
		return v1.RuntimeAgent{}, port.ErrAgentEnrollmentNotFound
	}

	request(detail, http.StatusNotFound)

	reader.get = func(port.AgentRuntimeScope, uuid.UUID) (v1.RuntimeAgent, error) { return second, nil }

	request(detail, http.StatusServiceUnavailable)

	reader.list = func(port.AgentRuntimeScope, port.AgentRuntimeQuery) []v1.RuntimeAgent {
		item := first
		item.Metadata.NamespaceUID = "previous"

		return []v1.RuntimeAgent{item}
	}

	request(path+pins, http.StatusServiceUnavailable)

	reader.get = func(port.AgentRuntimeScope, uuid.UUID) (v1.RuntimeAgent, error) {
		namespace, getErr := client.CoreV1().Namespaces().Get(t.Context(), scope.Namespace, metav1.GetOptions{})
		require.NoError(t, getErr)
		require.NoError(t, client.CoreV1().Namespaces().Delete(t.Context(), scope.Namespace, metav1.DeleteOptions{}))

		namespace.UID = "recreated"
		namespace.ResourceVersion = ""
		_, createErr := client.CoreV1().Namespaces().Create(t.Context(), namespace, metav1.CreateOptions{})
		require.NoError(t, createErr)

		return first, nil
	}

	request(detail, http.StatusForbidden)
	require.False(t, controller.VerifyAgentRuntimeScope(t.Context(), scope))
}
