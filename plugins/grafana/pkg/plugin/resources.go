package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

const configVersion = "opampcommander.io/v1alpha1"
const metadataList = "application/json;as=PartialObjectMetadataList;g=meta.k8s.io;v=v1"

// Metadata can still contain large annotations from kubectl client-side apply.
const configPageSize = 8

var configKinds = map[string]string{
	"agentgroups": "AgentGroup", "remoteconfigs": "RemoteConfig", "remoteconfigschemas": "RemoteConfigSchema",
	"endpoints": "Endpoint", "agentpackages": "AgentPackage",
}

var objectName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)
var agentUID = regexp.MustCompile(`^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)

type condition struct {
	Type               string `json:"type"`
	Status             string `json:"status"`
	Reason             string `json:"reason,omitempty"`
	ObservedGeneration int64  `json:"observedGeneration,omitempty"`
}

type configResource struct {
	Metadata struct {
		Name            string `json:"name"`
		Namespace       string `json:"namespace"`
		UID             string `json:"uid"`
		ResourceVersion string `json:"resourceVersion"`
		Generation      int64  `json:"generation"`
	} `json:"metadata"`
	Spec   json.RawMessage `json:"spec,omitempty"`
	Status struct {
		Conditions         []condition `json:"conditions,omitempty"`
		ObservedInputsHash string      `json:"observedInputsHash,omitempty"`
	} `json:"status"`
}

type configPage struct {
	Items    []configResource `json:"items"`
	Metadata struct {
		Continue string `json:"continue"`
	} `json:"metadata"`
}

func (d *Datasource) CallResource(ctx context.Context, request *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	path := strings.Split(strings.TrimPrefix(request.Path, "/"), "/")
	token := request.GetHTTPHeader(backend.OAuthIdentityIDTokenHeaderName)
	var result any
	var status backend.Status
	var err error
	switch {
	case len(path) == 2 && path[0] == "agents" && request.Method == http.MethodGet && agentUID.MatchString(path[1]):
		result, status, err = d.agentDetail(ctx, token, path[1])
	case len(path) == 3 && path[0] == "agents" && path[2] == "agentgroups" &&
		request.Method == http.MethodGet && agentUID.MatchString(path[1]):
		result, status, err = d.matchingAgentGroups(ctx, token, path[1], request.URL)
	case len(path) >= 2 && len(path) <= 3 && path[0] == "config" && configKinds[path[1]] != "":
		name := ""
		if len(path) == 3 {
			name = path[2]
			if len(name) > 253 || !objectName.MatchString(name) {
				return sendResource(sender, http.StatusBadRequest, map[string]string{"message": "Invalid Kubernetes resource name"})
			}
		}
		result, status, err = d.configResource(ctx, token, path[1], name, request)
	default:
		return sendResource(sender, http.StatusNotFound, map[string]string{"message": "Unknown Commander resource"})
	}
	if err != nil {
		return sendResource(sender, int(status), map[string]string{"message": err.Error()})
	}
	return sendResource(sender, int(status), result)
}

func sendResource(sender backend.CallResourceResponseSender, status int, result any) error {
	body, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return sender.Send(&backend.CallResourceResponse{
		Status: status,
		Headers: map[string][]string{
			"Content-Type":  {"application/json"},
			"Cache-Control": {"no-store"},
		},
		Body: body,
	})
}

func (d *Datasource) getAgent(ctx context.Context, token, uid string) (agent, backend.Status, error) {
	var item agent
	scope, status, err := d.readAgents(ctx, token, "get", uid, nil, &item)
	if err != nil {
		return agent{}, status, err
	}
	if item.Metadata.UID != uid || !d.validAgent(item, scope) {
		return agent{}, backend.StatusBadGateway, errors.New("Commander returned an Agent outside the verified runtime scope")
	}
	return item, backend.StatusOK, nil
}

func (d *Datasource) agentDetail(ctx context.Context, token, uid string) (any, backend.Status, error) {
	item, status, err := d.getAgent(ctx, token, uid)
	if err != nil {
		return nil, status, err
	}
	return map[string]any{
		"uid": uid, "name": item.name(), "namespace": item.Metadata.Namespace, "type": item.Metadata.Type,
		"connection": item.connection(), "connectionType": item.Status.ConnectionType,
		"health": item.health(), "lastReported": item.Status.LastReported, "configStatus": item.configStatus(),
		"desiredHash": item.Status.RemoteConfig.DesiredHash, "reportedHash": item.Status.RemoteConfig.ReportedHash,
		"lastConfigReport": item.Status.RemoteConfig.LastUpdatedAt, "lastConfigFailure": item.Status.RemoteConfig.LastFailedAt,
		"application": item.Metadata.Description.Identifying["service.name"],
		"host":        item.Metadata.Description.NonIdentifying["host.name"], "container": item.Metadata.Description.NonIdentifying["container.id"],
	}, backend.StatusOK, nil
}

func (d *Datasource) configResource(ctx context.Context, token, resource, name string,
	request *backend.CallResourceRequest,
) (any, backend.Status, error) {
	if d.settings.demoKubernetes() && !d.settings.AllowWrites && request.Method != http.MethodGet {
		return nil, backend.StatusForbidden, errors.New("demo configuration is read-only")
	}
	kube, kubeToken, status, err := d.configurationUpstream(token)
	if err != nil {
		return nil, status, err
	}
	endpoint := kube.JoinPath("apis", configVersion, "namespaces", d.settings.Namespace, resource, name)
	if request.Method == http.MethodGet {
		if name == "" {
			return d.listConfig(ctx, endpoint, kubeToken, request.URL, metadataList)
		}
		var item configResource
		code, err := requestJSON(ctx, d.kube, endpoint, http.MethodGet, kubeToken, "", "", nil, &item)
		if err != nil || code != http.StatusOK || item.Metadata.Name != name || item.Metadata.Namespace != d.settings.Namespace {
			status, failure := kubeFailure(code)
			return nil, status, failure
		}
		return item, backend.StatusOK, nil
	}

	if !d.settings.AllowWrites {
		return nil, backend.StatusForbidden, errors.New("configuration writes are disabled for this data source")
	}
	if (request.Method == http.MethodPost && name == "") ||
		((request.Method == http.MethodPatch || request.Method == http.MethodDelete) && name != "") {
		return d.writeConfig(ctx, endpoint, kubeToken, name, configKinds[resource], request)
	}
	return nil, backend.Status(http.StatusMethodNotAllowed), errors.New("unsupported configuration operation")
}

func (d *Datasource) listConfig(ctx context.Context, endpoint *url.URL, token, requestURL, accept string) (*configPage, backend.Status, error) {
	clientURL, err := url.Parse(requestURL)
	if err != nil {
		return nil, backend.StatusBadRequest, errors.New("invalid configuration request URL")
	}
	cursor := clientURL.Query().Get("continue")
	if len(cursor) > 16384 {
		return nil, backend.StatusBadRequest, errors.New("continuation token is too long")
	}
	params := url.Values{"limit": {strconv.Itoa(configPageSize)}}
	if cursor != "" {
		params.Set("continue", cursor)
	}
	endpoint.RawQuery = params.Encode()
	var response struct {
		Kind       string `json:"kind"`
		APIVersion string `json:"apiVersion"`
		configPage
	}
	code, err := requestJSON(ctx, d.kube, endpoint, http.MethodGet, token, "", accept, nil, &response)
	if err != nil || code != http.StatusOK || len(response.Items) > configPageSize || len(response.Metadata.Continue) > 16384 {
		status, failure := kubeFailure(code)
		return nil, status, failure
	}
	page := &response.configPage
	if page.Items == nil {
		if accept != metadataList || response.Kind != "PartialObjectMetadataList" || response.APIVersion != "meta.k8s.io/v1" {
			status, failure := kubeFailure(0)
			return nil, status, failure
		}
		page.Items = []configResource{}
	}
	for i := range page.Items {
		item := &page.Items[i]
		if item.Metadata.Namespace != d.settings.Namespace || item.Metadata.Name == "" {
			return nil, backend.StatusBadGateway, errors.New("Kubernetes returned a resource outside the configured namespace")
		}
		if accept == metadataList {
			item.Spec = nil
		}
	}
	return page, backend.StatusOK, nil
}

func (d *Datasource) matchingAgentGroups(ctx context.Context, token, uid, requestURL string) (any, backend.Status, error) {
	kube, kubeToken, status, err := d.configurationUpstream(token)
	if err != nil {
		return nil, status, err
	}
	item, status, err := d.getAgent(ctx, token, uid)
	if err != nil {
		return nil, status, err
	}
	endpoint := kube.JoinPath("apis", configVersion, "namespaces", d.settings.Namespace, "agentgroups")
	page, status, err := d.listConfig(ctx, endpoint, kubeToken, requestURL, "")
	if err != nil {
		return nil, status, err
	}
	matching := page.Items[:0]
	for _, group := range page.Items {
		var spec struct {
			Selector *struct {
				Identifying    map[string]string `json:"identifyingAttributes"`
				NonIdentifying map[string]string `json:"nonIdentifyingAttributes"`
			} `json:"selector"`
		}
		if json.Unmarshal(group.Spec, &spec) != nil || spec.Selector == nil {
			return nil, backend.StatusBadGateway, errors.New("Kubernetes returned an AgentGroup without a valid selector")
		}
		if matchesAttributes(spec.Selector.Identifying, item.Metadata.Description.Identifying) &&
			matchesAttributes(spec.Selector.NonIdentifying, item.Metadata.Description.NonIdentifying) {
			group.Spec = nil
			matching = append(matching, group)
		}
	}
	page.Items = matching
	return page, backend.StatusOK, nil
}

func matchesAttributes(selector, attributes map[string]string) bool {
	for key, want := range selector {
		if value, found := attributes[key]; !found || value != want {
			return false
		}
	}
	return true
}

func (d *Datasource) writeConfig(ctx context.Context, endpoint *url.URL, token, name, kind string,
	request *backend.CallResourceRequest,
) (any, backend.Status, error) {
	if len(request.Body) > 1<<20 {
		return nil, backend.StatusBadRequest, errors.New("configuration request exceeds 1 MiB")
	}
	var body []byte
	var err error
	contentType := "application/json"
	if request.Method != http.MethodDelete {
		var input struct {
			Name            string                     `json:"name"`
			ResourceVersion string                     `json:"resourceVersion"`
			Spec            map[string]json.RawMessage `json:"spec"`
		}
		if json.Unmarshal(request.Body, &input) != nil || input.Spec == nil {
			return nil, backend.StatusBadRequest, errors.New("the configuration spec must be a JSON object")
		}
		if request.Method == http.MethodPost {
			if len(input.Name) > 253 || !objectName.MatchString(input.Name) {
				return nil, backend.StatusBadRequest, errors.New("invalid Kubernetes resource name")
			}
			body, err = json.Marshal(map[string]any{
				"apiVersion": configVersion, "kind": kind, "spec": input.Spec,
				"metadata": map[string]string{"namespace": d.settings.Namespace, "name": input.Name},
			})
		} else {
			if input.ResourceVersion == "" {
				return nil, backend.StatusBadRequest, errors.New("refresh the resource before applying changes")
			}
			contentType = "application/json-patch+json"
			body, err = json.Marshal([]map[string]any{
				{"op": "test", "path": "/metadata/resourceVersion", "value": input.ResourceVersion},
				{"op": "replace", "path": "/spec", "value": input.Spec},
			})
		}
		endpoint.RawQuery = url.Values{
			"fieldManager": {"opampcommander-grafana"}, "fieldValidation": {"Strict"},
		}.Encode()
	} else {
		var preconditions struct {
			UID             string `json:"uid"`
			ResourceVersion string `json:"resourceVersion"`
		}
		if json.Unmarshal(request.Body, &preconditions) != nil || preconditions.UID == "" || preconditions.ResourceVersion == "" {
			return nil, backend.StatusBadRequest, errors.New("refresh the resource before deleting it")
		}
		body, err = json.Marshal(map[string]any{"preconditions": preconditions})
	}
	if err != nil {
		return nil, backend.StatusBadRequest, errors.New("invalid Kubernetes write request")
	}
	code, err := requestJSON(ctx, d.kube, endpoint, request.Method, token, contentType, "", body, nil)
	if err != nil || code < 200 || code >= 300 {
		if request.Method == http.MethodPatch && code == http.StatusUnprocessableEntity {
			return nil, backend.Status(code), errors.New("Kubernetes rejected the update; refresh to check the current version and validate the spec")
		}
		status, failure := kubeFailure(code)
		return nil, status, failure
	}
	return map[string]bool{"accepted": true}, backend.StatusOK, nil
}
