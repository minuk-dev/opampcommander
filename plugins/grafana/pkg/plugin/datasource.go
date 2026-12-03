package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"
	"github.com/grafana/grafana-plugin-sdk-go/backend/instancemgmt"
	"github.com/grafana/grafana-plugin-sdk-go/data"
)

const pageSize = 100
const maxResponseBytes = 4 << 20

var agentSearch = regexp.MustCompile(`^[a-zA-Z0-9-]{1,64}$`)

var namespacePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

var (
	_ backend.QueryDataHandler      = (*Datasource)(nil)
	_ backend.CheckHealthHandler    = (*Datasource)(nil)
	_ backend.CallResourceHandler   = (*Datasource)(nil)
	_ instancemgmt.InstanceDisposer = (*Datasource)(nil)
)

type settings struct {
	URL               string `json:"url"`
	Namespace         string `json:"namespace"`
	AllowInsecureHTTP bool   `json:"allowInsecureHTTP"`
	Demo              bool   `json:"demo"`
	DemoKubernetes    bool   `json:"demoKubernetes"`
	OAuthPassThru     bool   `json:"oauthPassThru"`
	KubernetesURL     string `json:"kubernetesURL"`
	KubernetesCA      string `json:"kubernetesCA"`
	NamespaceUID      string `json:"namespaceUID"`
	AllowWrites       bool   `json:"allowWrites"`
}

func (s settings) localDemo() bool {
	return s.Demo && !s.OAuthPassThru && s.KubernetesURL == ""
}

func (s settings) demoKubernetes() bool {
	return s.DemoKubernetes && s.localDemo()
}

type Datasource struct {
	settings settings
	token    string
	client   *http.Client
	kube     *http.Client
}

func NewDatasource(ctx context.Context, instance backend.DataSourceInstanceSettings) (instancemgmt.Instance, error) {
	var config settings
	if len(instance.JSONData) > 0 && json.Unmarshal(instance.JSONData, &config) != nil {
		return nil, errors.New("invalid Commander connection settings")
	}
	opts, err := instance.HTTPClientOptions(ctx)
	if err != nil {
		return nil, errors.New("invalid HTTP client settings")
	}
	if opts.TLS != nil && opts.TLS.InsecureSkipVerify && !config.localDemo() {
		return nil, errors.New("Commander TLS verification is required")
	}
	opts.ConfigureClient = func(_ httpclient.Options, client *http.Client) {
		client.Timeout = 10 * time.Second
		// Never forward credentials to a redirect target, including the same host.
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	client, err := httpclient.New(opts)
	if err != nil {
		return nil, errors.New("could not create Commander HTTP client")
	}
	ca := config.KubernetesCA
	if config.demoKubernetes() {
		ca, err = demoKubernetesCA(config.Namespace)
		if err != nil {
			return nil, err
		}
	}
	kube, err := newKubernetesClient(ca)
	if err != nil {
		return nil, err
	}
	return &Datasource{settings: config, token: instance.DecryptedSecureJSONData["token"], client: client, kube: kube}, nil
}

func (d *Datasource) Dispose() {
	d.client.CloseIdleConnections()
	d.kube.CloseIdleConnections()
}

func (d *Datasource) commanderURL() (*url.URL, error) {
	if d.settings.URL == "" || d.settings.Namespace == "" {
		return nil, errors.New("configure a Commander URL and namespace in the data source")
	}
	u, err := upstreamURL(d.settings.URL, d.settings.AllowInsecureHTTP)
	if err != nil {
		return nil, errors.New("Commander URL must be an HTTP(S) URL without credentials, query or fragment")
	}
	if !namespacePattern.MatchString(d.settings.Namespace) {
		return nil, errors.New("invalid configured namespace")
	}
	return u, nil
}

// Decode only the fields allowed into Grafana. Configurations and credentials
// from the management API must never become frames, error text or log messages.
type agent struct {
	Metadata struct {
		UID          string `json:"instanceUid"`
		Namespace    string `json:"namespace"`
		Type         string `json:"type"`
		Capabilities uint64 `json:"capabilities"`
		fleetScope
		Description struct {
			Identifying    map[string]string `json:"identifyingAttributes"`
			NonIdentifying map[string]string `json:"nonIdentifyingAttributes"`
		} `json:"description"`
	} `json:"metadata"`
	Status struct {
		Connected *bool `json:"connected"`
		Health    struct {
			Healthy *bool `json:"healthy"`
		} `json:"componentHealth"`
		LastReported   string `json:"lastReportedAt"`
		ConnectionType string `json:"connectionType"`
		RemoteConfig   struct {
			DesiredHash   string `json:"desiredHash"`
			ReportedHash  string `json:"reportedHash"`
			SyncStatus    string `json:"syncStatus"`
			LastUpdatedAt string `json:"lastUpdatedAt"`
			LastFailedAt  string `json:"lastFailedAt"`
		} `json:"remoteConfig"`
	} `json:"status"`
}

type agentPage struct {
	Items    []agent `json:"items"`
	Metadata struct {
		Continue string `json:"continue"`
	} `json:"metadata"`
}

func (d *Datasource) list(ctx context.Context, token, cursor, search string, connected bool) (*agentPage, backend.Status, error) {
	if len(cursor) > 4096 {
		return nil, backend.StatusBadRequest, errors.New("continuation token is too long")
	}
	params := url.Values{"limit": {fmt.Sprint(pageSize)}}
	if cursor != "" {
		params.Set("continue", cursor)
	}
	if search != "" {
		if !agentSearch.MatchString(search) {
			return nil, backend.StatusBadRequest, errors.New("Agent UID search accepts at most 64 letters, digits or hyphens")
		}
		params.Set("q", search)
	}
	if connected {
		params.Set("connected", "true")
	}
	var page agentPage
	scope, status, err := d.readAgents(ctx, token, "list", "", params, &page)
	if err != nil {
		return nil, status, err
	}
	if page.Items == nil || len(page.Items) > pageSize || len(page.Metadata.Continue) > 4096 {
		return nil, backend.StatusBadGateway, errors.New("invalid or oversized Commander agent list")
	}
	for _, item := range page.Items {
		if !d.validAgent(item, scope) {
			return nil, backend.StatusBadGateway, errors.New("Commander returned an Agent outside the verified runtime scope")
		}
	}
	return &page, backend.StatusOK, nil
}

func (a agent) connection() string {
	if a.Status.Connected == nil {
		return "Unknown"
	}
	if *a.Status.Connected {
		return "Connected"
	}
	return "Disconnected"
}

func (a agent) health() string {
	if a.Metadata.Capabilities&2048 == 0 || a.Status.Health.Healthy == nil {
		return "Unknown"
	}
	if *a.Status.Health.Healthy {
		return "Healthy"
	}
	return "Unhealthy"
}

func (a agent) name() string {
	if name := strings.TrimSpace(a.Metadata.Description.NonIdentifying["host.name"]); name != "" {
		return name
	}
	if name := strings.TrimSpace(a.Metadata.Description.Identifying["service.instance.id"]); name != "" {
		return name
	}
	return a.Metadata.UID
}

func (a agent) configStatus() string {
	switch a.Status.RemoteConfig.SyncStatus {
	case "Unassigned", "Unsupported", "Applied", "Applying", "Failed", "RolledBack", "Pending":
		return a.Status.RemoteConfig.SyncStatus
	default:
		return "Unknown"
	}
}

func (d *Datasource) QueryData(ctx context.Context, request *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	response := backend.NewQueryDataResponse()
	if len(request.Queries) > 10 {
		return nil, errors.New("at most 10 fleet queries are allowed per request")
	}
	for _, query := range request.Queries {
		var model struct {
			QueryType string `json:"queryType"`
			Cursor    string `json:"cursor"`
			Search    string `json:"search"`
			Connected bool   `json:"connected"`
		}
		if len(query.JSON) > 0 && json.Unmarshal(query.JSON, &model) != nil {
			response.Responses[query.RefID] = backend.ErrDataResponse(backend.StatusBadRequest, "invalid fleet query")
			continue
		}
		if model.QueryType != "" && model.QueryType != "fleet" {
			response.Responses[query.RefID] = backend.ErrDataResponse(backend.StatusBadRequest, "only fleet queries are supported")
			continue
		}
		page, status, err := d.list(ctx, request.GetHTTPHeader(backend.OAuthIdentityIDTokenHeaderName), model.Cursor, strings.TrimSpace(model.Search), model.Connected)
		if err != nil {
			response.Responses[query.RefID] = backend.ErrDataResponse(status, err.Error())
			continue
		}
		frame := data.NewFrame("fleet",
			data.NewField("Instance UID", nil, []string{}), data.NewField("Name", nil, []string{}),
			data.NewField("Namespace", nil, []string{}), data.NewField("Type", nil, []string{}),
			data.NewField("Connection", nil, []string{}), data.NewField("Health", nil, []string{}),
			data.NewField("Last reported", nil, []string{}), data.NewField("Configuration", nil, []string{}),
			data.NewField("Application", nil, []string{}), data.NewField("Host", nil, []string{}),
			data.NewField("Container", nil, []string{}),
		)
		frame.Meta = &data.FrameMeta{Custom: map[string]string{"namespace": d.settings.Namespace, "nextCursor": page.Metadata.Continue}}
		for _, item := range page.Items {
			frame.AppendRow(item.Metadata.UID, item.name(), item.Metadata.Namespace, item.Metadata.Type,
				item.connection(), item.health(), item.Status.LastReported, item.configStatus(),
				item.Metadata.Description.Identifying["service.name"], item.Metadata.Description.NonIdentifying["host.name"],
				item.Metadata.Description.NonIdentifying["container.id"])
		}
		response.Responses[query.RefID] = backend.DataResponse{Frames: data.Frames{frame}}
	}
	return response, nil
}

func (d *Datasource) CheckHealth(ctx context.Context, req *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	_, _, err := d.list(ctx, req.GetHTTPHeader(backend.OAuthIdentityIDTokenHeaderName), "", "", false)
	if err != nil {
		return &backend.CheckHealthResult{Status: backend.HealthStatusError, Message: err.Error()}, nil
	}
	return &backend.CheckHealthResult{Status: backend.HealthStatusOk, Message: "Read agents in namespace " + d.settings.Namespace}, nil
}
