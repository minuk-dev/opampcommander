package plugin

import (
	"net/http"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

func TestKubernetesDemoRejectsConfigurationWrites(t *testing.T) {
	t.Parallel()

	ds := &Datasource{settings: settings{Demo: true, DemoKubernetes: true}}
	for _, method := range []string{http.MethodPost, http.MethodPatch, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()

			_, status, err := ds.configResource(t.Context(), "", "agentgroups", "collectors",
				&backend.CallResourceRequest{Method: method})
			if status != backend.StatusForbidden || err == nil {
				t.Fatalf("demo write returned status %d and error %v", status, err)
			}
		})
	}
}
