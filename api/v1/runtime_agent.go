package v1

import "github.com/google/uuid"

// RuntimeAgent is the inventory projection for a verified Agent enrollment.
type RuntimeAgent struct {
	Metadata RuntimeAgentMetadata `json:"metadata"`
	Status   RuntimeAgentStatus   `json:"status"`
}

// RuntimeAgentMetadata carries the durable scope of this record.
//
//nolint:tagliatelle // Match the UID fields of the runtime namespace endpoint.
type RuntimeAgentMetadata struct {
	InstanceUID     uuid.UUID         `json:"instanceUid"`
	Namespace       string            `json:"namespace"`
	InstallationUID string            `json:"installationUID"`
	NamespaceUID    string            `json:"namespaceUID"`
	Type            string            `json:"type"`
	Capabilities    AgentCapabilities `json:"capabilities"`
	Description     AgentDescription  `json:"description"`
}

// RuntimeAgentStatus exposes scalar status only.
type RuntimeAgentStatus struct {
	Connected       bool                     `json:"connected"`
	ConnectionType  string                   `json:"connectionType"`
	LastReportedAt  string                   `json:"lastReportedAt,omitempty"`
	ComponentHealth RuntimeAgentHealth       `json:"componentHealth"`
	RemoteConfig    RuntimeAgentRemoteConfig `json:"remoteConfig"`
}

// RuntimeAgentHealth distinguishes an unknown report from a negative report.
type RuntimeAgentHealth struct {
	Healthy *bool `json:"healthy,omitempty"`
}

// RuntimeAgentRemoteConfig reports reconciliation and acknowledgment without payloads.
type RuntimeAgentRemoteConfig struct {
	DesiredHash   []byte `json:"desiredHash,omitempty"`
	ReportedHash  []byte `json:"reportedHash,omitempty"`
	SyncStatus    string `json:"syncStatus"`
	LastUpdatedAt string `json:"lastUpdatedAt,omitempty"`
	LastFailedAt  string `json:"lastFailedAt,omitempty"`
}
