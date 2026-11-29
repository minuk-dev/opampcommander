package helper

import (
	v1 "github.com/minuk-dev/opampcommander/api/v1"
	agentmodel "github.com/minuk-dev/opampcommander/pkg/apiserver/domain/agent"
)

const maxRuntimeReportedHashSize = 64

// MapRuntimeAgent omits config, certificate material and free-form error strings.
func (mapper *Mapper) MapRuntimeAgent(agent *agentmodel.Agent, detail bool) v1.RuntimeAgent {
	metadata := agent.Metadata
	description := v1.AgentDescription{
		IdentifyingAttributes: fieldsForFleet(
			metadata.Description.IdentifyingAttributes, "service.name", "service.instance.id",
		),
		NonIdentifyingAttributes: fieldsForFleet(metadata.Description.NonIdentifyingAttributes, "host.name", "container.id"),
	}

	if detail {
		description.IdentifyingAttributes = metadata.Description.IdentifyingAttributes
		description.NonIdentifyingAttributes = metadata.Description.NonIdentifyingAttributes
	}

	var healthy *bool
	if metadata.Capabilities.HasReportsHealth() && agent.Status.HealthReported {
		healthy = new(agent.Status.ComponentHealth.Healthy)
	}

	ack := mapRemoteConfigAcknowledgment(agent)
	if len(ack.ReportedHash) > maxRuntimeReportedHashSize {
		ack.ReportedHash = nil
	}

	return v1.RuntimeAgent{
		Metadata: v1.RuntimeAgentMetadata{
			InstanceUID: metadata.InstanceUID, Namespace: metadata.Namespace, Type: string(metadata.Description.AgentType()),
			InstallationUID: metadata.InstallationUID, NamespaceUID: metadata.NamespaceUID,
			Capabilities: v1.AgentCapabilities(metadata.Capabilities), Description: description,
		},
		Status: v1.RuntimeAgentStatus{
			Connected:       agent.IsConnectedAt(mapper.clock.Now(), mapper.connectionStaleness),
			ConnectionType:  agent.Status.ConnectionType.String(),
			LastReportedAt:  remoteConfigReportTime(agent.Status.LastReportedAt),
			ComponentHealth: v1.RuntimeAgentHealth{Healthy: healthy},
			RemoteConfig: v1.RuntimeAgentRemoteConfig{
				DesiredHash: ack.DesiredHash, ReportedHash: ack.ReportedHash, SyncStatus: ack.SyncStatus,
				LastUpdatedAt: ack.LastUpdatedAt, LastFailedAt: ack.LastFailedAt,
			},
		},
	}
}

func fieldsForFleet(attrs map[string]string, fields ...string) map[string]string {
	selected := make(map[string]string, len(fields))
	for _, key := range fields {
		if value, ok := attrs[key]; ok && len(value) <= 1024 {
			selected[key] = value
		}
	}

	return selected
}
