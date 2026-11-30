package opamp

import (
	"crypto/x509"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/minuk-dev/opampcommander/pkg/apiserver/application/port"
)

const runtimeAgentURN = "urn:opampcommander:agent:"

func certificateScope(cert *x509.Certificate) (port.AgentRuntimeScope, bool) {
	var scope port.AgentRuntimeScope

	for _, uri := range cert.URIs {
		identity, native := strings.CutPrefix(uri.String(), runtimeAgentURN)
		if !native {
			continue
		}

		parts := strings.Split(identity, ":")
		if scope != (port.AgentRuntimeScope{}) || len(parts) != 3 || parts[0] == "" || parts[2] == "" ||
			len(validation.IsDNS1123Label(parts[1])) != 0 {
			return port.AgentRuntimeScope{}, false
		}

		scope = port.AgentRuntimeScope{InstallationUID: parts[0], Namespace: parts[1], NamespaceUID: parts[2]}
	}

	return scope, true
}
