package plugin_test

import (
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/minuk-dev/opampcommander/plugins/grafana/pkg/plugin"
)

const fixtureAgent = "2d991ea6-df99-42c2-88d0-48f8652d35e5"

func oauthDatasource(t *testing.T, kube *httptest.Server, commanderURL string, allowWrites bool) *plugin.Datasource {
	t.Helper()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: kube.Certificate().Raw})
	config, err := json.Marshal(map[string]any{
		"url": commanderURL, "namespace": "collectors", "namespaceUID": "expected-namespace-uid",
		"oauthPassThru": true, "kubernetesURL": kube.URL, "kubernetesCA": string(ca), "allowWrites": allowWrites,
		"tlsAuthWithCACert": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	instance, err := plugin.NewDatasource(t.Context(), backend.DataSourceInstanceSettings{
		JSONData: config, DecryptedSecureJSONData: map[string]string{"token": "private-upstream", "tlsCACert": string(ca)},
	})
	if err != nil {
		t.Fatal(err)
	}
	ds := instance.(*plugin.Datasource)
	t.Cleanup(ds.Dispose)
	return ds
}

func TestOAuthFleetEnforcesCallerAndNamespace(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, token, namespaceUID string
		recordInstallationUID     string
		recordNamespaceUID        string
		want                      backend.Status
		wantCommander             int64
	}{
		{"missing ID token", "", "expected-namespace-uid", "", "", backend.StatusUnauthorized, 0},
		{"rejected ID token", "expired-token", "expected-namespace-uid", "", "", backend.StatusUnauthorized, 0},
		{"no namespace permission", "bob-token", "expected-namespace-uid", "", "", backend.StatusForbidden, 0},
		{"recreated namespace", "alice-token", "new-namespace-uid", "", "", backend.StatusForbidden, 1},
		{"missing scoped route", "alice-token", "expected-namespace-uid", "", "", backend.Status(http.StatusServiceUnavailable), 2},
		{"legacy unscoped Agent", "alice-token", "expected-namespace-uid", "", "", backend.StatusBadGateway, 3},
		{"old namespace record after a verified lookup", "alice-token", "expected-namespace-uid", "expected-installation", "old-namespace", backend.StatusBadGateway, 3},
		{"foreign installation", "alice-token", "expected-namespace-uid", "foreign", "expected-namespace-uid", backend.StatusBadGateway, 3},
		{"allowed namespace", "alice-token", "expected-namespace-uid", "expected-installation", "expected-namespace-uid", backend.StatusOK, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			kube := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Path != "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews" ||
					r.Header.Get("Authorization") != "Bearer "+tc.token || r.Header.Get("Impersonate-User") != "" {
					t.Error("incorrect caller or authorization review")
				}
				var review struct {
					Spec struct {
						ResourceAttributes map[string]string
					}
				}
				if json.NewDecoder(r.Body).Decode(&review) != nil {
					t.Error("invalid review")
				}
				attrs := review.Spec.ResourceAttributes
				if attrs["namespace"] != "collectors" || attrs["group"] != "runtime.opampcommander.io" ||
					attrs["resource"] != "agents" || attrs["verb"] != "list" || attrs["name"] != "" {
					t.Errorf("incorrect authorization scope: %+v", attrs)
				}
				if tc.token == "expired-token" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"status":{"allowed":%t}}`, tc.token == "alice-token")
			}))
			t.Cleanup(kube.Close)
			var commanderCalls atomic.Int64
			commander := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				commanderCalls.Add(1)
				if r.Header.Get("Authorization") != "Bearer private-upstream" {
					t.Error("caller token or unrelated credential leaked upstream")
				}
				switch r.URL.Path {
				case "/api/runtime/v1/namespaces/collectors":
					fmt.Fprintf(w, `{"name":"collectors","namespaceUID":%q,"installationUID":"expected-installation"}`, tc.namespaceUID)
				case "/api/runtime/v1/namespaces/collectors/agents":
					if r.URL.Query().Get("namespaceUID") != "expected-namespace-uid" ||
						r.URL.Query().Get("installationUID") != "expected-installation" {
						t.Error("namespace and installation UIDs must constrain the upstream query")
					}
					if tc.want == backend.Status(http.StatusServiceUnavailable) {
						http.NotFound(w, r)
						return
					}
					fmt.Fprintf(w, `{"items":[{"metadata":{"instanceUid":%q,"namespace":"collectors","installationUID":%q,"namespaceUID":%q},"status":{"remoteConfig":{"syncStatus":"RolledBack"},"effectiveConfig":{"secret":"never-visible"}}}]}`,
						fixtureAgent, tc.recordInstallationUID, tc.recordNamespaceUID)
				default:
					t.Error("unexpected Commander endpoint", r.URL.Path)
				}
			}))
			t.Cleanup(commander.Close)
			// The Kubernetes and Commander test endpoints share the TLS test server certificate.
			ds := oauthDatasource(t, kube, commander.URL, false)
			request := &backend.QueryDataRequest{Queries: []backend.DataQuery{{RefID: "A", JSON: json.RawMessage(`{"namespace":"foreign"}`)}}}
			request.SetHTTPHeader(backend.OAuthIdentityIDTokenHeaderName, tc.token)
			request.SetHTTPHeader("Impersonate-User", "other-user")
			resp, err := ds.QueryData(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			result := resp.Responses["A"]
			if tc.want == backend.StatusOK {
				if result.Error != nil || len(result.Frames) != 1 || result.Frames[0].Fields[7].At(0) != "RolledBack" {
					t.Fatalf("expected a projected fleet result, got %+v", result)
				}
			} else if result.Status != tc.want || result.Error == nil || len(result.Frames) > 0 {
				t.Fatalf("expected denial %v without frames, got %+v", tc.want, result)
			}
			if got := commanderCalls.Load(); got != tc.wantCommander {
				t.Errorf("Commander calls = %d, want %d", got, tc.wantCommander)
			}
		})
	}
}

func TestConfigurationOperationsUseCallerAndFixedPaths(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, method, path, body, token string
		writes                          bool
		want                            int
		calls                           int64
	}{
		{"allowed metadata list", "GET", "config/agentgroups", "", "alice-token", false, 200, 1},
		{"large RemoteConfigs list", "GET", "config/remoteconfigs", "", "alice-token", false, 200, 1},
		{"forbidden list", "GET", "config/agentgroups", "", "bob-token", false, 403, 1},
		{"secret route disabled", "GET", "config/secrets", "", "alice-token", false, 404, 0},
		{"missing token", "GET", "config/agentgroups", "", "", false, 401, 0},
		{"read-only by default", "POST", "config/agentgroups", `{"name":"example","spec":{"selector":{}}}`, "alice-token", false, 403, 0},
		{"create only in source namespace", "POST", "config/agentgroups", `{"name":"example","namespace":"foreign","spec":{"selector":{}}}`, "alice-token", true, 200, 1},
		{"replace spec uses version", "PATCH", "config/agentgroups/example", `{"resourceVersion":"9","spec":{"selector":{}}}`, "alice-token", true, 200, 1},
		{"stale patch fails", "PATCH", "config/agentgroups/example", `{"resourceVersion":"8","spec":{"selector":{}}}`, "alice-token", true, 422, 1},
		{"delete uses preconditions", "DELETE", "config/agentgroups/example", `{"resourceVersion":"9","uid":"object-uid"}`, "alice-token", true, 200, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int64
			kube := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				endpoint := "/apis/opampcommander.io/v1alpha1/namespaces/collectors/" + strings.TrimPrefix(tc.path, "config/")
				if r.Method != tc.method || r.URL.Path != endpoint || r.Header.Get("Authorization") != "Bearer "+tc.token ||
					r.Header.Get("Impersonate-User") != "" {
					t.Error("incorrect downstream request", r.Method, r.URL.Path)
				}
				if tc.token == "bob-token" {
					w.WriteHeader(http.StatusForbidden)
					fmt.Fprint(w, "private denial details")
					return
				}
				if tc.method == "GET" {
					if r.URL.Query().Get("limit") != "8" || r.URL.Query().Get("continue") != "next+page" {
						t.Error("incorrect bounded cursor")
					}
					if r.Header.Get("Accept") != "application/json;as=PartialObjectMetadataList;g=meta.k8s.io;v=v1" {
						t.Error("list must negotiate metadata-only")
						if tc.path == "config/remoteconfigs" {
							fmt.Fprint(w, strings.Repeat("x", (4<<20)+1))
							return
						}
					}
					fmt.Fprint(w, `{"kind":"PartialObjectMetadataList","items":[{"metadata":{"name":"example","namespace":"collectors"}}]}`)
					return
				}
				if tc.method == "PATCH" {
					var patch []struct {
						Op, Path string
						Value    json.RawMessage
					}
					if json.NewDecoder(r.Body).Decode(&patch) != nil || len(patch) != 2 {
						t.Error("invalid JSON patch")
						return
					}
					if r.Header.Get("Content-Type") != "application/json-patch+json" ||
						r.URL.Query().Get("fieldValidation") != "Strict" ||
						patch[0].Op != "test" || patch[0].Path != "/metadata/resourceVersion" ||
						patch[1].Op != "replace" || patch[1].Path != "/spec" || string(patch[1].Value) != `{"selector":{}}` {
						t.Errorf("patch must check the version then replace the spec: %+v", patch)
					}
					if string(patch[0].Value) != `"9"` {
						w.WriteHeader(http.StatusUnprocessableEntity)
					}
					return
				}
				var payload struct {
					Metadata      map[string]string
					Preconditions map[string]string
				}
				if json.NewDecoder(r.Body).Decode(&payload) != nil {
					t.Error("invalid write body")
				}
				switch tc.method {
				case "POST":
					if payload.Metadata["namespace"] != "collectors" || payload.Metadata["name"] != "example" ||
						r.URL.Query().Get("fieldValidation") != "Strict" {
						t.Error("create must use the configured namespace, validated name and strict field validation")
					}
					w.WriteHeader(http.StatusCreated)
				case "DELETE":
					if payload.Preconditions["resourceVersion"] != "9" || payload.Preconditions["uid"] != "object-uid" {
						t.Error("delete did not preserve UID and version")
					}
				}
			}))
			t.Cleanup(kube.Close)
			ds := oauthDatasource(t, kube, "", tc.writes)
			request := &backend.CallResourceRequest{
				Method: tc.method, Path: tc.path, URL: "/?continue=next%2Bpage&namespace=foreign", Body: []byte(tc.body),
			}
			request.SetHTTPHeader(backend.OAuthIdentityIDTokenHeaderName, tc.token)
			request.SetHTTPHeader("Impersonate-User", "other-user")
			err := ds.CallResource(t.Context(), request, backend.CallResourceResponseSenderFunc(func(resp *backend.CallResourceResponse) error {
				if resp.Status != tc.want || strings.Contains(string(resp.Body), "private ") {
					t.Errorf("unexpected response: status %d, %s", resp.Status, resp.Body)
				}
				return nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			if got := calls.Load(); got != tc.calls {
				t.Errorf("Kubernetes calls = %d, want %d", got, tc.calls)
			}
		})
	}
}
