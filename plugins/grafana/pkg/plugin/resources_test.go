package plugin_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

func TestConfigurationListsEmptyKubernetesMetadata(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"empty metadata", `{"kind":"PartialObjectMetadataList","apiVersion":"meta.k8s.io/v1","items":null}`, http.StatusOK},
		{"invalid list", `{"items":null}`, http.StatusBadGateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			kube := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, tc.body)
			}))
			t.Cleanup(kube.Close)
			ds := oauthDatasource(t, kube, "https://commander.example.test", false)
			request := &backend.CallResourceRequest{Method: http.MethodGet, Path: "config/remoteconfigschemas", URL: "/"}
			request.SetHTTPHeader(backend.OAuthIdentityIDTokenHeaderName, "alice-token")
			if err := ds.CallResource(t.Context(), request, backend.CallResourceResponseSenderFunc(func(resp *backend.CallResourceResponse) error {
				if resp.Status != tc.status {
					t.Errorf("status %d, want %d: %s", resp.Status, tc.status, resp.Body)
				}
				if tc.status == http.StatusOK && !strings.Contains(string(resp.Body), `"items":[]`) {
					t.Errorf("expected empty list: %s", resp.Body)
				}
				return nil
			})); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestMatchingAgentGroups(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, recordNamespace string
		allowGroups           bool
		want                  int
		wantGroupRequests     int64
	}{
		{"matches both attribute sets", "expected-namespace-uid", true, 200, 1},
		{"requires Kubernetes list authorization", "expected-namespace-uid", false, 403, 1},
		{"rejects previous namespace Agent before querying groups", "previous-namespace", true, 502, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var groupRequests atomic.Int64
			kube := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer alice-token" {
					t.Error("Kubernetes must authorize the actual caller")
				}
				switch r.URL.Path {
				case "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews":
					var review struct {
						Spec struct {
							ResourceAttributes map[string]string
						}
					}
					if json.NewDecoder(r.Body).Decode(&review) != nil ||
						review.Spec.ResourceAttributes["verb"] != "get" ||
						review.Spec.ResourceAttributes["name"] != fixtureAgent {
						t.Error("must authorize this Agent's detail")
					}
					w.WriteHeader(http.StatusCreated)
					fmt.Fprint(w, `{"status":{"allowed":true}}`)
				case "/apis/opampcommander.io/v1alpha1/namespaces/collectors/agentgroups":
					groupRequests.Add(1)
					if !tc.allowGroups {
						w.WriteHeader(http.StatusForbidden)
						return
					}
					if r.URL.Query().Get("continue") != "group+cursor" {
						t.Error("group pagination cursor was not preserved")
					}
					fmt.Fprint(w, `{"metadata":{"continue":"next"},"items":[
						{"metadata":{"name":"all-agents","namespace":"collectors"},"spec":{"selector":{}}},
						{"metadata":{"name":"us-gateway","namespace":"collectors"},"spec":{"selector":{"identifyingAttributes":{"service.name":"gateway"},"nonIdentifyingAttributes":{"region":"us"}},"remoteConfigs":[{"name":"private-config"}]}},
						{"metadata":{"name":"eu-gateway","namespace":"collectors"},"spec":{"selector":{"nonIdentifyingAttributes":{"region":"eu"}}}},
						{"metadata":{"name":"missing-empty","namespace":"collectors"},"spec":{"selector":{"identifyingAttributes":{"absent":""}}}}
					]}`)
				default:
					t.Errorf("unexpected Kubernetes path %s", r.URL.Path)
				}
			}))
			t.Cleanup(kube.Close)
			commander := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/runtime/v1/namespaces/collectors":
					fmt.Fprint(w, `{"name":"collectors","installationUID":"installation","namespaceUID":"expected-namespace-uid"}`)
				case "/api/runtime/v1/namespaces/collectors/agents/" + fixtureAgent:
					if r.URL.Query().Get("namespaceUID") != "expected-namespace-uid" || r.URL.Query().Get("installationUID") != "installation" {
						t.Error("Agent lookup must use both verified UIDs")
					}
					fmt.Fprintf(w, `{"metadata":{"instanceUid":%q,"namespace":"collectors","installationUID":"installation","namespaceUID":%q,"description":{"identifyingAttributes":{"service.name":"gateway"},"nonIdentifyingAttributes":{"region":"us"}}}}`, fixtureAgent, tc.recordNamespace)
				default:
					t.Errorf("unexpected Commander path %s", r.URL.Path)
				}
			}))
			t.Cleanup(commander.Close)
			ds := oauthDatasource(t, kube, commander.URL, false)
			request := &backend.CallResourceRequest{
				Method: "GET", Path: "agents/" + fixtureAgent + "/agentgroups", URL: "/?continue=group%2Bcursor",
			}
			request.SetHTTPHeader(backend.OAuthIdentityIDTokenHeaderName, "alice-token")
			if err := ds.CallResource(t.Context(), request, backend.CallResourceResponseSenderFunc(func(resp *backend.CallResourceResponse) error {
				if resp.Status != tc.want {
					t.Errorf("status %d, want %d: %s", resp.Status, tc.want, resp.Body)
				}
				if tc.want == 200 {
					body := string(resp.Body)
					for _, name := range []string{"all-agents", "us-gateway", `"continue":"next"`} {
						if !strings.Contains(body, name) {
							t.Errorf("missing projected match %q: %s", name, body)
						}
					}
					for _, name := range []string{"eu-gateway", "missing-empty", "private-config"} {
						if strings.Contains(body, name) {
							t.Errorf("unexpected match or spec %q: %s", name, body)
						}
					}
				}
				return nil
			})); err != nil {
				t.Fatal(err)
			}
			if got := groupRequests.Load(); got != tc.wantGroupRequests {
				t.Errorf("group requests = %d, want %d", got, tc.wantGroupRequests)
			}
		})
	}
}
