package plugin

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

const demoServiceAccountPath = "/var/run/secrets/kubernetes.io/serviceaccount/"

func demoKubernetesCA(namespace string) (string, error) {
	raw, err := os.ReadFile(demoServiceAccountPath + "namespace")
	if err != nil || !namespacePattern.MatchString(namespace) || strings.TrimSpace(string(raw)) != namespace {
		return "", errors.New("configure the Kubernetes demo data source for Grafana's own pod namespace")
	}
	ca, err := os.ReadFile(demoServiceAccountPath + "ca.crt")
	if err != nil || len(ca) == 0 {
		return "", errors.New("mount the demo service account CA in the Grafana pod")
	}
	return string(ca), nil
}

func newKubernetesClient(pem string) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	if pem != "" {
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM([]byte(pem)) {
			return nil, errors.New("invalid Kubernetes CA certificate")
		}
		transport.TLSClientConfig.RootCAs = roots
	}
	return &http.Client{
		Transport: transport,
		Timeout:   10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}

func upstreamURL(raw string, allowHTTP bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && allowHTTP)) {
		return nil, errors.New("invalid upstream URL")
	}
	return u, nil
}

func requestJSON(ctx context.Context, client *http.Client, endpoint *url.URL, method, token, contentType, accept string,
	body []byte, target any,
) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	if accept == "" {
		accept = "application/json"
	}
	req.Header.Set("Accept", accept)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 || target == nil {
		return response.StatusCode, nil
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return 0, err
	}
	if len(raw) > maxResponseBytes {
		return 0, errors.New("response exceeds the configured limit")
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return 0, err
	}
	return response.StatusCode, nil
}

func (d *Datasource) kubernetesURL(token string) (*url.URL, backend.Status, error) {
	if !d.settings.OAuthPassThru || !namespacePattern.MatchString(d.settings.Namespace) {
		return nil, backend.StatusBadRequest, errors.New("configure a data source namespace and enable Forward OAuth Identity")
	}
	u, err := upstreamURL(d.settings.KubernetesURL, false)
	if err != nil {
		return nil, backend.StatusBadRequest, errors.New("configure a trusted HTTPS Kubernetes API URL")
	}
	if !validKubernetesToken(token) {
		return nil, backend.StatusUnauthorized, errors.New("sign in to Grafana with Kubernetes-compatible OIDC")
	}
	return u, backend.StatusOK, nil
}

func validKubernetesToken(token string) bool {
	return token != "" && len(token) <= 64<<10 && !strings.ContainsAny(token, " \t\r\n,")
}

func (d *Datasource) configurationUpstream(userToken string) (*url.URL, string, backend.Status, error) {
	if !d.settings.demoKubernetes() {
		endpoint, status, err := d.kubernetesURL(userToken)
		return endpoint, userToken, status, err
	}
	// Re-read the projected credential so Kubernetes can rotate it.
	raw, err := os.ReadFile(demoServiceAccountPath + "token")
	token := strings.TrimSpace(string(raw))
	if err != nil || !validKubernetesToken(token) {
		return nil, "", backend.Status(http.StatusServiceUnavailable), errors.New("mount the demo service account token in the Grafana pod")
	}
	return &url.URL{Scheme: "https", Host: "kubernetes.default.svc"}, token, backend.StatusOK, nil
}

func kubeFailure(code int) (backend.Status, error) {
	switch code {
	case http.StatusUnauthorized:
		return backend.StatusUnauthorized, errors.New("Kubernetes rejected the OIDC session; sign in to Grafana again")
	case http.StatusForbidden:
		return backend.StatusForbidden, errors.New("Kubernetes denied this operation in the configured namespace")
	case http.StatusNotFound:
		return backend.StatusNotFound, errors.New("Kubernetes resource not found")
	case http.StatusConflict:
		return backend.Status(code), errors.New("Kubernetes reported a conflict; refresh before retrying")
	case http.StatusGone:
		return backend.Status(code), errors.New("Kubernetes pagination expired; return to the first page")
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return backend.Status(code), errors.New("Kubernetes rejected the resource or request; validate the manifest with kubectl")
	default:
		return backend.StatusBadGateway, errors.New("Kubernetes API is unavailable or returned an invalid response")
	}
}

func (d *Datasource) authorizeAgentRead(ctx context.Context, token, verb, name string) (backend.Status, error) {
	kube, status, err := d.kubernetesURL(token)
	if err != nil {
		return status, err
	}
	spec, err := json.Marshal(map[string]any{
		"apiVersion": "authorization.k8s.io/v1",
		"kind":       "SelfSubjectAccessReview",
		"spec": map[string]any{"resourceAttributes": map[string]string{
			"group": "runtime.opampcommander.io", "resource": "agents", "verb": verb,
			"namespace": d.settings.Namespace, "name": name,
		}},
	})
	if err != nil {
		return kubeFailure(0)
	}
	var review struct {
		Status struct {
			Allowed         bool   `json:"allowed"`
			Denied          bool   `json:"denied"`
			EvaluationError string `json:"evaluationError"`
		} `json:"status"`
	}
	code, err := requestJSON(ctx, d.kube, kube.JoinPath("apis/authorization.k8s.io/v1/selfsubjectaccessreviews"),
		http.MethodPost, token, "application/json", "", spec, &review)
	if err != nil || code != http.StatusCreated {
		return kubeFailure(code)
	}
	if review.Status.EvaluationError != "" {
		return kubeFailure(0)
	}
	if !review.Status.Allowed || review.Status.Denied {
		return kubeFailure(http.StatusForbidden)
	}
	return backend.StatusOK, nil
}

type fleetScope struct {
	InstallationUID string `json:"installationUID"`
	NamespaceUID    string `json:"namespaceUID"`
}

func (d *Datasource) fleetNamespace(ctx context.Context, commander *url.URL) (fleetScope, backend.Status, error) {
	if d.settings.NamespaceUID == "" {
		return fleetScope{}, backend.StatusBadRequest, errors.New("configure the Kubernetes namespace UID for Agent reads")
	}
	var namespace struct {
		Name string `json:"name"`
		fleetScope
	}
	code, err := requestJSON(ctx, d.client, commander.JoinPath("api/runtime/v1/namespaces", d.settings.Namespace),
		http.MethodGet, d.token, "", "", nil, &namespace)
	if err != nil || code != http.StatusOK || namespace.Name != d.settings.Namespace ||
		namespace.NamespaceUID != d.settings.NamespaceUID || namespace.InstallationUID == "" {
		return fleetScope{}, backend.StatusForbidden, errors.New("Commander could not verify the configured namespace UID")
	}
	return namespace.fleetScope, backend.StatusOK, nil
}

func (d *Datasource) readAgents(ctx context.Context, token, verb, name string, params url.Values, target any) (fleetScope, backend.Status, error) {
	commander, err := d.commanderURL()
	if err != nil {
		return fleetScope{}, backend.StatusBadRequest, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var scope fleetScope
	var endpoint *url.URL
	if d.settings.localDemo() {
		endpoint = commander.JoinPath("api/v1/namespaces", d.settings.Namespace, "agents", name)
		if verb == "list" && params.Has("q") {
			endpoint = endpoint.JoinPath("search")
		}
	} else {
		if commander.Scheme != "https" {
			return scope, backend.StatusBadRequest, errors.New("use a private HTTPS Commander upstream for OAuth fleet access")
		}
		if status, err := d.authorizeAgentRead(ctx, token, verb, name); err != nil {
			return scope, status, err
		}
		var status backend.Status
		scope, status, err = d.fleetNamespace(ctx, commander)
		if err != nil {
			return scope, status, err
		}
		// The namespace lookup alone cannot scope the historical name-keyed Agent API.
		endpoint = commander.JoinPath("api/runtime/v1/namespaces", d.settings.Namespace, "agents", name)
		if params == nil {
			params = make(url.Values)
		}
		params.Set("installationUID", scope.InstallationUID)
		params.Set("namespaceUID", scope.NamespaceUID)
	}
	endpoint.RawQuery = params.Encode()
	code, err := requestJSON(ctx, d.client, endpoint, http.MethodGet, d.token, "", "", nil, target)
	if err != nil {
		return scope, backend.StatusBadGateway, errors.New("Commander request failed or returned an invalid response")
	}
	switch code {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return scope, backend.StatusUnauthorized, errors.New("Commander upstream requires valid credentials; check the data source token")
	case http.StatusForbidden:
		return scope, backend.StatusForbidden, errors.New("Commander denied access to this namespace")
	case http.StatusNotFound:
		if !d.settings.localDemo() {
			if verb == "list" {
				return scope, backend.Status(http.StatusServiceUnavailable), errors.New("UID-scoped Commander Fleet API is unavailable")
			}
			return scope, backend.StatusNotFound, errors.New("Agent or UID-scoped Commander Fleet API not found")
		}
		return scope, backend.StatusNotFound, errors.New("Agent not found")
	default:
		return scope, backend.StatusBadGateway, fmt.Errorf("Commander returned HTTP %d", code)
	}
	if !d.settings.localDemo() {
		current, status, err := d.fleetNamespace(ctx, commander)
		if err != nil {
			return scope, status, err
		}
		if current != scope {
			return scope, backend.StatusForbidden, errors.New("Commander runtime scope changed during the request")
		}
	}
	return scope, backend.StatusOK, nil
}

// Verify the scope of the records themselves, even when discovery succeeded.
func (d *Datasource) validAgent(item agent, scope fleetScope) bool {
	return item.Metadata.UID != "" && item.Metadata.Namespace == d.settings.Namespace &&
		(d.settings.localDemo() || item.Metadata.fleetScope == scope)
}
