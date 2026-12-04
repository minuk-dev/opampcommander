package agentmodel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/samber/lo"

	"github.com/minuk-dev/opampcommander/pkg/apiserver/domain/agent/agent"
	"github.com/minuk-dev/opampcommander/pkg/apiserver/domain/model/vo"
)

var (
	// ErrUnsupportedRemoteConfigContentType is returned when the remote config content type is not supported.
	ErrUnsupportedRemoteConfigContentType = errors.New("unsupported remote config content type")
	// ErrUnsupportedAgentOperation is returned when the agent does not support the requested operation.
	ErrUnsupportedAgentOperation = errors.New("unsupported agent operation")
)

// Agent is a domain model to control opamp agent by opampcommander.
type Agent struct {
	Metadata AgentMetadata
	Spec     AgentSpec
	Status   AgentStatus
}

// NewAgent creates a new agent with the given instance UID.
// It initializes all fields with default values.
// You can optionally pass AgentOption functions to customize the agent.
//
//nolint:funlen // Agent has many fields requiring initialization
func NewAgent(instanceUID uuid.UUID, opts ...AgentOption) *Agent {
	agent := &Agent{
		//exhaustruct:ignore
		Metadata: AgentMetadata{
			InstanceUID: instanceUID,
			Namespace:   DefaultNamespaceName,
		},
		//exhaustruct:ignore
		Spec: AgentSpec{
			NewInstanceUID:    uuid.Nil,
			RestartInfo:       nil,
			RemoteConfig:      nil,
			ConnectionInfo:    nil,
			PackagesAvailable: nil,
		},
		Status: AgentStatus{
			ActiveClientCertificateHash: nil,
			RemoteConfigStatus: AgentRemoteConfigStatus{
				LastRemoteConfigHash: nil,
				LastFailedHash:       nil,
				LastFailedError:      "",
				LastFailedAt:         time.Time{},
				Status:               RemoteConfigStatusUnset,
				ErrorMessage:         "",
				LastUpdatedAt:        time.Time{},
			},
			ConnectionSettingsStatus: AgentConnectionSettingsStatus{
				LastConnectionSettingsHash: nil,
				Status:                     ConnectionSettingsStatusUnset,
				ErrorMessage:               "",
			},
			EffectiveConfig: AgentEffectiveConfig{
				ConfigMap: AgentConfigMap{
					ConfigMap: make(map[string]AgentConfigFile),
				},
			},
			//exhaustruct:ignore
			PackageStatuses: AgentPackageStatuses{
				Packages: make(map[string]AgentPackageStatusEntry),
			},
			//exhaustruct:ignore
			ComponentHealth: AgentComponentHealth{
				StartTime:          time.Now(),
				ComponentHealthMap: make(map[string]AgentComponentHealth),
			},
			//exhaustruct:ignore
			AvailableComponents: AgentAvailableComponents{
				Components: make(map[string]ComponentDetails),
			},
			HealthReported: false,
			Conditions: []AgentCondition{
				{
					Type:               AgentConditionTypeRegistered,
					LastTransitionTime: time.Now(),
					Status:             AgentConditionStatusTrue,
					Reason:             "system",
					Message:            "Agent registered",
				},
			},
			Connected:      false,
			ConnectionType: ConnectionTypeUnknown,
			SequenceNum:    0,
			LastReportedAt: time.Time{},
			LastReportedTo: "",
		},
	}

	// Apply options
	for _, opt := range opts {
		opt(agent)
	}

	return agent
}

// ApplyRemoteConfig applies a remote config to the agent.
func (a *Agent) ApplyRemoteConfig(
	agentRemoteConfigName string,
	agentConfigFile AgentConfigFile,
) error {
	if a.Spec.RemoteConfig == nil {
		a.Spec.RemoteConfig = &AgentSpecRemoteConfig{
			ConfigMap: AgentConfigMap{
				ConfigMap: make(map[string]AgentConfigFile),
			},
		}
	}

	if a.Spec.RemoteConfig.ConfigMap.ConfigMap == nil {
		a.Spec.RemoteConfig.ConfigMap.ConfigMap = make(map[string]AgentConfigFile)
	}

	a.Spec.RemoteConfig.ConfigMap.ConfigMap[agentRemoteConfigName] = agentConfigFile

	return nil
}

// IsConnected checks if the agent is currently connected.
func (a *Agent) IsConnected(_ context.Context) bool {
	return !a.Status.LastReportedAt.IsZero()
}

// DefaultConnectionStaleness is the default age above which an agent's last
// reported timestamp marks it as no-longer-connected. Set to 3× the typical
// OpAMP heartbeat interval (30s) so a single missed heartbeat does not flip
// the agent's connected state.
const DefaultConnectionStaleness = 90 * time.Second

// IsConnectedAt reports whether the agent is effectively connected at `now`,
// combining the explicit Status.Connected flag with heartbeat staleness.
//
// The explicit flag captures genuine disconnect events (currently only fired
// on WebSocket close). The staleness check catches HTTP-polling agents that
// simply stop polling without any disconnect signal — their Status.Connected
// stays true after the last poll, but their LastReportedAt drifts past the
// staleness window.
func (a *Agent) IsConnectedAt(now time.Time, staleness time.Duration) bool {
	if !a.Status.Connected {
		return false
	}

	if a.Status.LastReportedAt.IsZero() {
		return false
	}

	return now.Sub(a.Status.LastReportedAt) < staleness
}

// NeedFullStateCommand checks if the agent needs to send a ReportFullState command.
func (a *Agent) NeedFullStateCommand() bool {
	return !a.HasInstanceUID() || !a.Metadata.IsComplete()
}

// HasPendingServerMessages checks if there are any pending server messages for the agent.
func (a *Agent) HasPendingServerMessages() bool {
	return a.NeedFullStateCommand() ||
		a.HasRemoteConfig() ||
		a.ShouldBeRestarted()
}

// HasInstanceUID checks if the agent has a valid instance UID.
func (a *Agent) HasInstanceUID() bool {
	return a.Spec.NewInstanceUID != uuid.Nil
}

// ShouldBeRestarted checks if the agent should be restarted to apply a command that requires a restart.
func (a *Agent) ShouldBeRestarted() bool {
	if a.Spec.RestartInfo == nil {
		return false
	}

	return a.Spec.RestartInfo.ShouldBeRestarted(a.Status.ComponentHealth.StartTime)
}

// ShouldBeRestarted checks if the agent should be restarted to apply a command that requires a restart.
func (a *AgentRestartInfo) ShouldBeRestarted(agentStartTime time.Time) bool {
	if a == nil {
		return false
	}

	return !a.RequiredRestartedAt.IsZero() &&
		a.RequiredRestartedAt.After(agentStartTime)
}

// IsRestartSupported checks if the agent supports restart command.
func (a *Agent) IsRestartSupported() bool {
	return a.Metadata.Capabilities.HasAcceptsRestartCommand()
}

// SetRestartRequired sets the restart required information for the agent.
func (a *Agent) SetRestartRequired(requiredAt time.Time) error {
	if !a.IsRestartSupported() {
		return ErrUnsupportedAgentOperation
	}

	if a.Spec.RestartInfo == nil {
		a.Spec.RestartInfo = &AgentRestartInfo{
			RequiredRestartedAt: time.Time{},
		}
	}

	a.Spec.RestartInfo.RequiredRestartedAt = requiredAt

	return nil
}

// ConnectedServerID returns the server the agent is currently connected to.
func (a *Agent) ConnectedServerID() (string, error) {
	return a.Status.LastReportedTo, nil
}

// AgentOption is a function that configures an Agent.
type AgentOption func(*Agent)

// WithDescription sets the agent description.
func WithDescription(description *agent.Description) AgentOption {
	return func(a *Agent) {
		if description != nil {
			a.Metadata.Description = *description
		}
	}
}

// WithNamespace sets the agent namespace. An empty value is ignored so the
// caller's pre-set default (e.g. DefaultNamespaceName) is preserved.
func WithNamespace(namespace string) AgentOption {
	return func(a *Agent) {
		if namespace != "" {
			a.Metadata.Namespace = namespace
		}
	}
}

// WithCapabilities sets the agent capabilities.
func WithCapabilities(capabilities *agent.Capabilities) AgentOption {
	return func(a *Agent) {
		if capabilities != nil {
			a.Metadata.Capabilities = *capabilities
		}
	}
}

// WithCustomCapabilities sets the agent custom capabilities.
func WithCustomCapabilities(customCapabilities *AgentCustomCapabilities) AgentOption {
	return func(a *Agent) {
		if customCapabilities != nil {
			a.Metadata.CustomCapabilities = *customCapabilities
		}
	}
}

// WithEffectiveConfig sets the agent effective config.
func WithEffectiveConfig(effectiveConfig *AgentEffectiveConfig) AgentOption {
	return func(a *Agent) {
		if effectiveConfig != nil {
			a.Status.EffectiveConfig = *effectiveConfig
		}
	}
}

// WithComponentHealth sets the agent component health.
func WithComponentHealth(componentHealth *AgentComponentHealth) AgentOption {
	return func(a *Agent) {
		if componentHealth != nil {
			a.Status.ComponentHealth = *componentHealth
		}
	}
}

// WithPackageStatuses sets the agent package statuses.
func WithPackageStatuses(packageStatuses *AgentPackageStatuses) AgentOption {
	return func(a *Agent) {
		if packageStatuses != nil {
			a.Status.PackageStatuses = *packageStatuses
		}
	}
}

// WithAvailableComponents sets the agent available components.
func WithAvailableComponents(availableComponents *AgentAvailableComponents) AgentOption {
	return func(a *Agent) {
		if availableComponents != nil {
			a.Status.AvailableComponents = *availableComponents
		}
	}
}

// AgentMetadata is a domain model to control opamp agent metadata.
type AgentMetadata struct {
	// InstanceUID is a unique identifier for the agent instance.
	// It is generated by the agent and should not change between restarts of the agent.
	InstanceUID uuid.UUID

	// Namespace is the namespace the agent belongs to.
	// Derived from "service.namespace", preferring a non-empty identifying attribute.
	// Defaults to "default" if not specified.
	Namespace string

	// The verified UIDs bind a native Agent to one namespace incarnation.
	InstallationUID string
	NamespaceUID    string

	// ResourceVersion is an optimistic-concurrency token. It is 0 for an agent that
	// has never been persisted and is incremented by the persistence layer on every
	// successful write. A write only succeeds if the stored version still equals the
	// version this in-memory copy was loaded with; otherwise the persistence layer
	// returns port.ErrConflict so a concurrent writer (another HA node, the reconcile
	// loop, an API call) cannot be silently clobbered. Callers must not set this by
	// hand — load via GetAgent, mutate, then SaveAgent.
	ResourceVersion int64

	// Description is a agent description defined in the opamp protocol.
	// It is set by the agent and should not change between restarts of the agent.
	// It can be changed by the agent at any time.
	Description agent.Description

	// Capabilities is a agent capabilities defined in the opamp protocol.
	Capabilities agent.Capabilities

	// CustomCapabilities is a list of custom capabilities that the Agent supports.
	CustomCapabilities AgentCustomCapabilities
}

// IsComplete checks if all required metadata fields are populated.
// Returns true if the agent has reported its description and capabilities.
func (am *AgentMetadata) IsComplete() bool {
	// Check if Description has any attributes
	hasDescription := len(am.Description.IdentifyingAttributes) > 0 ||
		len(am.Description.NonIdentifyingAttributes) > 0

	// Check if Capabilities is not zero (unset)
	hasCapabilities := am.Capabilities != 0

	return hasDescription && hasCapabilities
}

// AgentStatus is a domain model to control opamp agent status.
type AgentStatus struct {
	ActiveClientCertificateHash []byte
	RemoteConfigStatus          AgentRemoteConfigStatus
	ConnectionSettingsStatus    AgentConnectionSettingsStatus
	EffectiveConfig             AgentEffectiveConfig
	PackageStatuses             AgentPackageStatuses
	ComponentHealth             AgentComponentHealth
	HealthReported              bool
	AvailableComponents         AgentAvailableComponents

	// Conditions is a list of conditions that apply to the agent.
	// WARNING: Do NOT use Conditions for MongoDB queries or aggregations.
	// The Conditions field can be null which causes MongoDB aggregation errors
	// (e.g., $anyElementTrue's argument must be an array, but is null).
	// Use the following indexed fields instead:
	// - Connected (bool): for connection status queries
	// - ComponentHealth.Healthy (bool): for health status queries
	Conditions []AgentCondition

	Connected      bool
	ConnectionType ConnectionType

	SequenceNum    uint64
	LastReportedAt time.Time
	// LastReportedTo is the ID of the server the agent last reported to.
	// When you want to get Server object, use `GetServerByID` function from ServerUsecase.
	LastReportedTo string
}

// AgentCondition represents a condition of an agent.
type AgentCondition struct {
	// Type is the type of the condition.
	Type AgentConditionType
	// LastTransitionTime is the last time the condition transitioned.
	LastTransitionTime time.Time
	// Status is the status of the condition.
	Status AgentConditionStatus
	// Reason is the identifier of the user or system that triggered the condition.
	Reason string
	// Message is a human readable message indicating details about the condition.
	Message string
}

// AgentConditionType represents the type of an agent condition.
type AgentConditionType string

const (
	// AgentConditionTypeConnected represents the condition when the agent is connected.
	AgentConditionTypeConnected AgentConditionType = "Connected"
	// AgentConditionTypeHealthy represents the condition when the agent is healthy.
	AgentConditionTypeHealthy AgentConditionType = "Healthy"
	// AgentConditionTypeConfigured represents the condition when the agent has been configured.
	AgentConditionTypeConfigured AgentConditionType = "Configured"
	// AgentConditionTypeRegistered represents the condition when the agent has been registered.
	AgentConditionTypeRegistered AgentConditionType = "Registered"
	// AgentConditionTypeInstanceUIDConflict records that another agent attempted to use this
	// agent's instanceUID and was redirected to a freshly issued one.
	AgentConditionTypeInstanceUIDConflict AgentConditionType = "InstanceUIDConflict"
	// AgentConditionTypeRemoteConfigApplied records the result of an agent group assigning a
	// remote config to this agent: True when the config was applied to a config-accepting
	// agent, False when a group assigned a config but the agent cannot accept remote config
	// (missing the AcceptsRemoteConfig capability) so it will never be delivered.
	AgentConditionTypeRemoteConfigApplied AgentConditionType = "RemoteConfigApplied"
)

// AgentConditionStatus represents the status of an agent condition.
type AgentConditionStatus string

const (
	// AgentConditionStatusTrue represents a true condition status.
	AgentConditionStatusTrue AgentConditionStatus = "True"
	// AgentConditionStatusFalse represents a false condition status.
	AgentConditionStatusFalse AgentConditionStatus = "False"
	// AgentConditionStatusUnknown represents an unknown condition status.
	AgentConditionStatusUnknown AgentConditionStatus = "Unknown"
)

// AgentSpec is a domain model to control opamp agent spec.
type AgentSpec struct {
	// NewInstanceUID is a new instance UID to inform the agent of its new identity.
	NewInstanceUID uuid.UUID

	// RestartInfo contains information about agent restart.
	RestartInfo *AgentRestartInfo

	// ConnectionInfo is the connection offer computed from matching agent groups.
	ConnectionInfo *ConnectionInfo

	// RemoteConfig is exclusively owned and replaced by matching agent groups.
	RemoteConfig *AgentSpecRemoteConfig

	// PackagesAvailable is the packages available for the agent.
	PackagesAvailable *AgentSpecPackage
}

// AgentSpecRemoteConfig represents the remote config specification for an agent.
type AgentSpecRemoteConfig struct {
	ConfigMap AgentConfigMap
}

// AgentSpecPackage represents the package specification for an agent.
type AgentSpecPackage struct {
	// Packages is a list of package names available for the agent.
	Packages []string
}

// Hash computes the hash of the agent spec packages.
func (a *AgentSpecPackage) Hash() (vo.Hash, error) {
	data, err := json.Marshal(a.Packages)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal agent spec packages for hashing: %w", err)
	}

	hash, err := vo.NewHash(data)
	if err != nil {
		return nil, fmt.Errorf("failed to create hash for agent spec packages: %w", err)
	}

	return hash, nil
}

type connectionSettings struct {
	headers     map[string][]string
	certificate *AgentCertificate
}

// ConnectionOption is a function option for configuring connection settings.
type ConnectionOption interface {
	apply(cs *connectionSettings)
}

// ConnectionOptionFunc is a function that implements ConnectionOption.
type ConnectionOptionFunc func(*connectionSettings)

func (f ConnectionOptionFunc) apply(cs *connectionSettings) {
	f(cs)
}

// WithHeaders sets the headers for the connection.
func WithHeaders(headers map[string][]string) ConnectionOption {
	return ConnectionOptionFunc(func(cs *connectionSettings) {
		cs.headers = headers
	})
}

// WithCertificate sets the certificate for the connection.
func WithCertificate(certificate *AgentCertificate) ConnectionOption {
	return ConnectionOptionFunc(func(cs *connectionSettings) {
		cs.certificate = certificate
	})
}

// SetOpAMPConnectionSettings sets OpAMP connection settings for the agent.
func (a *Agent) SetOpAMPConnectionSettings(endpoint string, opts ...ConnectionOption) error {
	//exhaustruct:ignore
	settings := &connectionSettings{}
	for _, opt := range opts {
		opt.apply(settings)
	}

	err := a.Spec.ConnectionInfo.SetOpAMP(AgentOpAMPConnectionSettings{
		DestinationEndpoint: endpoint,
		Headers:             settings.headers,
		Certificate:         settings.certificate,
	})
	if err != nil {
		return fmt.Errorf("failed to set OpAMP connection settings: %w", err)
	}

	return nil
}

// SetMetricsConnectionSettings sets metrics connection settings for the agent.
func (a *Agent) SetMetricsConnectionSettings(endpoint string, opts ...ConnectionOption) error {
	//exhaustruct:ignore
	settings := &connectionSettings{}
	for _, opt := range opts {
		opt.apply(settings)
	}

	err := a.Spec.ConnectionInfo.SetOwnMetrics(AgentTelemetryConnectionSettings{
		DestinationEndpoint: endpoint,
		Headers:             settings.headers,
		Certificate:         settings.certificate,
	})
	if err != nil {
		return fmt.Errorf("failed to set metrics connection settings: %w", err)
	}

	return nil
}

// SetLogsConnectionSettings sets logs connection settings for the agent.
func (a *Agent) SetLogsConnectionSettings(endpoint string, opts ...ConnectionOption) error {
	//exhaustruct:ignore
	settings := &connectionSettings{}
	for _, opt := range opts {
		opt.apply(settings)
	}

	err := a.Spec.ConnectionInfo.SetOwnLogs(AgentTelemetryConnectionSettings{
		DestinationEndpoint: endpoint,
		Headers:             settings.headers,
		Certificate:         settings.certificate,
	})
	if err != nil {
		return fmt.Errorf("failed to set logs connection settings: %w", err)
	}

	return nil
}

// SetTracesConnectionSettings sets traces connection settings for the agent.
func (a *Agent) SetTracesConnectionSettings(endpoint string, opts ...ConnectionOption) error {
	//exhaustruct:ignore
	settings := &connectionSettings{}
	for _, opt := range opts {
		opt.apply(settings)
	}

	err := a.Spec.ConnectionInfo.SetOwnTraces(AgentTelemetryConnectionSettings{
		DestinationEndpoint: endpoint,
		Headers:             settings.headers,
		Certificate:         settings.certificate,
	})
	if err != nil {
		return fmt.Errorf("failed to set traces connection settings: %w", err)
	}

	return nil
}

// SetOtherConnectionSettings sets other connection settings for the agent.
func (a *Agent) SetOtherConnectionSettings(name, endpoint string, opts ...ConnectionOption) error {
	//exhaustruct:ignore
	settings := &connectionSettings{}
	for _, opt := range opts {
		opt.apply(settings)
	}

	existingConnections := a.Spec.ConnectionInfo.OtherConnections()
	existingConnections[name] = AgentOtherConnectionSettings{
		DestinationEndpoint: endpoint,
		Headers:             settings.headers,
		Certificate:         settings.certificate,
	}

	err := a.Spec.ConnectionInfo.SetOtherConnection(name, existingConnections[name])
	if err != nil {
		return fmt.Errorf("failed to set other connection settings: %w", err)
	}

	return nil
}

// IsOpAMPConnectionSettingsSupported checks if the agent supports OpAMP connection settings.
func (a *Agent) IsOpAMPConnectionSettingsSupported() bool {
	return a.Metadata.Capabilities.HasAcceptsOpAMPConnectionSettings()
}

// IsOwnMetricsSupported checks if the agent supports reporting its own metrics.
func (a *Agent) IsOwnMetricsSupported() bool {
	return a.Metadata.Capabilities.HasReportsOwnTraces()
}

// IsOwnLogsSupported checks if the agent supports reporting its own logs.
func (a *Agent) IsOwnLogsSupported() bool {
	return a.Metadata.Capabilities.HasReportsOwnLogs()
}

// IsOwnTracesSupported checks if the agent supports reporting its own traces.
func (a *Agent) IsOwnTracesSupported() bool {
	return a.Metadata.Capabilities.HasReportsOwnMetrics()
}

// IsOtherConnectionSettingsSupported checks if the agent supports other connection settings.
func (a *Agent) IsOtherConnectionSettingsSupported() bool {
	return a.Metadata.Capabilities.HasAcceptsOpAMPConnectionSettings()
}

// ApplyConnectionSettings applies connection settings to the agent from agent group.
func (a *Agent) ApplyConnectionSettings(
	opamp *AgentOpAMPConnectionSettings,
	ownMetrics *AgentTelemetryConnectionSettings,
	ownLogs *AgentTelemetryConnectionSettings,
	ownTraces *AgentTelemetryConnectionSettings,
	otherConnections map[string]AgentOtherConnectionSettings,
) error {
	connectionInfo, err := NewConnectionInfo(opamp, ownMetrics, ownLogs, ownTraces, otherConnections)
	if err != nil {
		return fmt.Errorf("failed to create connection info: %w", err)
	}

	a.Spec.ConnectionInfo = connectionInfo

	return nil
}

// ConnectionInfo represents connection information for the agent.
type ConnectionInfo struct {
	Hash vo.Hash

	opamp            *AgentOpAMPConnectionSettings
	ownMetrics       *AgentTelemetryConnectionSettings
	ownLogs          *AgentTelemetryConnectionSettings
	ownTraces        *AgentTelemetryConnectionSettings
	otherConnections map[string]AgentOtherConnectionSettings
}

// AgentOpAMPConnectionSettings represents OpAMP connection settings for an agent.
type AgentOpAMPConnectionSettings struct {
	DestinationEndpoint string
	Headers             map[string][]string
	Certificate         *AgentCertificate
}

// AgentTelemetryConnectionSettings represents telemetry connection settings for an agent.
type AgentTelemetryConnectionSettings struct {
	DestinationEndpoint string
	Headers             map[string][]string
	Certificate         *AgentCertificate
}

// AgentOtherConnectionSettings represents other connection settings for an agent.
type AgentOtherConnectionSettings struct {
	DestinationEndpoint string
	Headers             map[string][]string
	Certificate         *AgentCertificate
}

// HasEndpoint reports whether these settings carry a usable destination endpoint.
func (s *AgentOpAMPConnectionSettings) HasEndpoint() bool {
	return s != nil && s.DestinationEndpoint != ""
}

// HasEndpoint reports whether these settings carry a usable destination endpoint.
func (s *AgentTelemetryConnectionSettings) HasEndpoint() bool {
	return s != nil && s.DestinationEndpoint != ""
}

// HasEndpoint reports whether these settings carry a usable destination endpoint.
func (s *AgentOtherConnectionSettings) HasEndpoint() bool {
	return s != nil && s.DestinationEndpoint != ""
}

// AgentCertificate represents a certificate used by an agent for secure communications.
type AgentCertificate struct {
	Cert       []byte
	PrivateKey []byte
	CaCert     []byte
}

// IsEmpty reports whether the certificate carries no material (and treats a nil certificate
// as empty).
func (c *AgentCertificate) IsEmpty() bool {
	return c == nil || (len(c.Cert) == 0 && len(c.PrivateKey) == 0 && len(c.CaCert) == 0)
}

// NewConnectionInfo creates a new ConnectionInfo with the given settings.
func NewConnectionInfo(
	opamp *AgentOpAMPConnectionSettings,
	ownMetrics *AgentTelemetryConnectionSettings,
	ownLogs *AgentTelemetryConnectionSettings,
	ownTraces *AgentTelemetryConnectionSettings,
	otherConnections map[string]AgentOtherConnectionSettings,
) (*ConnectionInfo, error) {
	// Normalize nil maps so persistence round trips preserve the offer hash.
	connectionInfo := &ConnectionInfo{
		Hash:             nil,
		opamp:            opamp,
		ownMetrics:       ownMetrics,
		ownLogs:          ownLogs,
		ownTraces:        ownTraces,
		otherConnections: lo.CoalesceMapOrEmpty(otherConnections),
	}

	err := connectionInfo.updateHash()
	if err != nil {
		return nil, fmt.Errorf("failed to create connection info: %w", err)
	}

	return connectionInfo, nil
}

// OpAMP returns the OpAMP connection settings.
func (ci *ConnectionInfo) OpAMP() *AgentOpAMPConnectionSettings {
	return ci.opamp
}

// OwnMetrics returns the own metrics connection settings.
func (ci *ConnectionInfo) OwnMetrics() *AgentTelemetryConnectionSettings {
	return ci.ownMetrics
}

// OwnLogs returns the own logs connection settings.
func (ci *ConnectionInfo) OwnLogs() *AgentTelemetryConnectionSettings {
	return ci.ownLogs
}

// OwnTraces returns the own traces connection settings.
func (ci *ConnectionInfo) OwnTraces() *AgentTelemetryConnectionSettings {
	return ci.ownTraces
}

// OtherConnections returns the other connection settings.
func (ci *ConnectionInfo) OtherConnections() map[string]AgentOtherConnectionSettings {
	ret := maps.Clone(ci.otherConnections)
	if ret == nil {
		ret = make(map[string]AgentOtherConnectionSettings)
	}

	return ret
}

// SetOpAMP sets the OpAMP connection settings.
func (ci *ConnectionInfo) SetOpAMP(settings AgentOpAMPConnectionSettings) error {
	ci.opamp = &settings

	return ci.updateHash()
}

// SetOwnMetrics sets the own metrics connection settings.
func (ci *ConnectionInfo) SetOwnMetrics(settings AgentTelemetryConnectionSettings) error {
	ci.ownMetrics = &settings

	return ci.updateHash()
}

// SetOwnLogs sets the own logs connection settings.
func (ci *ConnectionInfo) SetOwnLogs(settings AgentTelemetryConnectionSettings) error {
	ci.ownLogs = &settings

	return ci.updateHash()
}

// SetOwnTraces sets the own traces connection settings.
func (ci *ConnectionInfo) SetOwnTraces(settings AgentTelemetryConnectionSettings) error {
	ci.ownTraces = &settings

	return ci.updateHash()
}

// SetOtherConnection sets the other connection settings.
func (ci *ConnectionInfo) SetOtherConnection(name string, settings AgentOtherConnectionSettings) error {
	if ci.otherConnections == nil {
		ci.otherConnections = make(map[string]AgentOtherConnectionSettings)
	}

	ci.otherConnections[name] = settings

	return ci.updateHash()
}

// HasConnectionSettings checks if there are any connection settings configured.
func (ci *ConnectionInfo) HasConnectionSettings() bool {
	if ci == nil {
		return false
	}

	return ci.opamp.HasEndpoint() ||
		ci.ownMetrics.HasEndpoint() ||
		ci.ownLogs.HasEndpoint() ||
		ci.ownTraces.HasEndpoint() ||
		len(ci.otherConnections) > 0
}

func (ci *ConnectionInfo) updateHash() error {
	var buf bytes.Buffer

	encoder := json.NewEncoder(&buf)

	err := encoder.Encode(map[string]any{
		"opamp":            ci.opamp,
		"ownMetrics":       ci.ownMetrics,
		"ownLogs":          ci.ownLogs,
		"ownTraces":        ci.ownTraces,
		"otherConnections": ci.otherConnections,
	})
	if err != nil {
		return fmt.Errorf("failed to encode connection info for hash: %w", err)
	}

	ci.Hash, err = vo.NewHash(buf.Bytes())
	if err != nil {
		return fmt.Errorf("failed to compute hash for connection info: %w", err)
	}

	return nil
}

// OpAMPConnectionSettings represents OpAMP connection settings.
type OpAMPConnectionSettings struct {
	DestinationEndpoint string
	Headers             map[string][]string
	CertificateName     *string
}

// TelemetryConnectionSettings represents telemetry connection settings.
type TelemetryConnectionSettings struct {
	DestinationEndpoint string
	Headers             map[string][]string
	CertificateName     *string
}

// OtherConnectionSettings represents other connection settings.
type OtherConnectionSettings struct {
	DestinationEndpoint string
	Headers             map[string][]string
	CertificateName     *string
}

// AgentRestartInfo is a domain model to control opamp agent restart information.
type AgentRestartInfo struct {
	// RequiredRestartedAt is the time when the agent is required to be
	// restarted to apply a command that requires a restart.
	RequiredRestartedAt time.Time
}

// AgentComponentHealth is a domain model to control opamp agent component health.
type AgentComponentHealth struct {
	// Set to true if the Agent is up and healthy.
	Healthy bool

	// Timestamp since the Agent is up
	StartTime time.Time

	// Human-readable error message if the Agent is in erroneous state. SHOULD be set when healthy==false.
	LastError string

	// Component status represented as a string.
	// The status values are defined by agent-specific semantics and not at the protocol level.
	Status string

	// The time when the component status was observed.
	StatusTime time.Time

	// A map to store more granular, sub-component health.
	// It can nest as deeply as needed to describe the underlying system.
	ComponentHealthMap map[string]AgentComponentHealth
}

// AgentEffectiveConfig is the effective configuration of the agent.
type AgentEffectiveConfig struct {
	ConfigMap AgentConfigMap
}

// AgentConfigMap is a map of configuration files.
type AgentConfigMap struct {
	// The config_map field of the AgentConfigSet message is a map of configuration files, where keys are file names.
	ConfigMap map[string]AgentConfigFile
}

// AgentConfigFile is a configuration file.
type AgentConfigFile struct {
	// The body field contains the raw bytes of the configuration file.
	// The content, format and encoding of the raw bytes is Agent type-specific and is outside the concerns of OpAMP
	// protocol.
	Body []byte

	// content_type is an optional field. It is a MIME Content-Type that describes what's contained in the body field,
	// for example "text/yaml". The content_type reported in the Effective Configuration in the Agent's status report may
	// be used for example by the Server to visualize the reported configuration nicely in a UI.
	ContentType string
}

// AgentRemoteConfigStatus is the status of the remote configuration.
type AgentRemoteConfigStatus struct {
	LastFailedHash       []byte
	LastFailedError      string
	LastFailedAt         time.Time
	LastRemoteConfigHash []byte
	Status               RemoteConfigStatus
	ErrorMessage         string
	LastUpdatedAt        time.Time
}

// AgentConnectionSettingsStatus is the status of the connection settings.
type AgentConnectionSettingsStatus struct {
	LastConnectionSettingsHash []byte
	Status                     ConnectionSettingsStatus
	ErrorMessage               string
}

// ConnectionSettingsStatus represents the status of connection settings.
type ConnectionSettingsStatus int32

const (
	// ConnectionSettingsStatusUnset means status is not set.
	ConnectionSettingsStatusUnset ConnectionSettingsStatus = 0
	// ConnectionSettingsStatusApplied means connection settings have been applied.
	ConnectionSettingsStatusApplied ConnectionSettingsStatus = 1
	// ConnectionSettingsStatusApplying means connection settings are being applied.
	ConnectionSettingsStatusApplying ConnectionSettingsStatus = 2
	// ConnectionSettingsStatusFailed means applying connection settings failed.
	ConnectionSettingsStatusFailed ConnectionSettingsStatus = 3
)

// AgentPackageStatuses is a map of package statuses.
type AgentPackageStatuses struct {
	Packages                     map[string]AgentPackageStatusEntry
	ServerProvidedAllPackgesHash []byte
	ErrorMessage                 string
}

// AgentPackageStatusEntry is the status of a package.
type AgentPackageStatusEntry struct {
	Name                 string
	AgentHasVersion      string
	AgentHasHash         []byte
	ServerOfferedVersion string
	Status               AgentPackageStatusEnum
	ErrorMessage         string
}

// AgentPackageStatusEnum is an enum that represents the status of a package.
type AgentPackageStatusEnum int32

// AgentPackageStatusEnum values
// The AgentPackageStatusEnum enum is defined in the opamp protocol.
const (
	AgentPackageStatusEnumInstalled      = 0
	AgentPackageStatusEnumInstallPending = 1
	AgentPackageStatusEnumInstalling     = 2
	AgentPackageStatusEnumInstallFailed  = 3
	AgentPackageStatusEnumDownloading    = 4
)

// AgentCustomCapabilities is a list of custom capabilities that the Agent supports.
type AgentCustomCapabilities struct {
	Capabilities []string
}

// AgentAvailableComponents is a map of available components.
type AgentAvailableComponents struct {
	Components map[string]ComponentDetails
	Hash       []byte
}

// ComponentDetails is a details of a component.
type ComponentDetails struct {
	Metadata        map[string]string
	SubComponentMap map[string]ComponentDetails
}

// ReportDescription is a method to report the description of the agent.
func (a *Agent) ReportDescription(desc *agent.Description) error {
	if desc == nil {
		return nil // No description to report
	}

	a.Metadata.Description = *desc

	// Derive namespace from service.namespace, preferring identifying over non-identifying.
	// When absent, the agent keeps the namespace it was constructed with (the
	// configured default applied at creation time), so no hardcoded fallback is used.
	if ns := desc.Service().Namespace; ns != "" && a.Metadata.InstallationUID == "" {
		a.Metadata.Namespace = ns
	}

	return nil
}

// ReportComponentHealth is a method to report the component health of the agent.
func (a *Agent) ReportComponentHealth(health *AgentComponentHealth) error {
	if health == nil {
		return nil // No health to report
	}

	a.Status.ComponentHealth = *health
	a.Status.HealthReported = true

	return nil
}

// ReportCapabilities is a method to report the capabilities of the agent.
func (a *Agent) ReportCapabilities(capabilities *agent.Capabilities) error {
	if capabilities == nil {
		return nil // No capabilities to report
	}

	a.Metadata.Capabilities = *capabilities

	return nil
}

// ReportEffectiveConfig is a method to report the effective configuration of the agent.
func (a *Agent) ReportEffectiveConfig(config *AgentEffectiveConfig) error {
	if config == nil {
		return nil // No effective config to report
	}

	a.Status.EffectiveConfig = *config

	return nil
}

// ReportRemoteConfigStatus is a method to report the remote configuration status of the agent.
func (a *Agent) ReportRemoteConfigStatus(status *AgentRemoteConfigStatus) error {
	if status == nil {
		return nil // No remote config status to report
	}

	previous := a.Status.RemoteConfigStatus
	// Older persisted reports did not retain a separate failure record.
	if previous.Status == RemoteConfigStatusFailed && len(previous.LastFailedHash) == 0 {
		previous.LastFailedHash = previous.LastRemoteConfigHash
		previous.LastFailedError = previous.ErrorMessage
		previous.LastFailedAt = previous.LastUpdatedAt
	}

	a.Status.RemoteConfigStatus = *status
	a.Status.RemoteConfigStatus.LastFailedHash = cloneByteSlice(previous.LastFailedHash)
	a.Status.RemoteConfigStatus.LastFailedError = previous.LastFailedError
	a.Status.RemoteConfigStatus.LastFailedAt = previous.LastFailedAt

	if status.Status != RemoteConfigStatusFailed || len(status.LastRemoteConfigHash) == 0 {
		return nil
	}

	if len(previous.LastFailedHash) != 0 && !bytes.Equal(previous.LastFailedHash, status.LastRemoteConfigHash) {
		// A failure while restoring an older config must not trigger redelivery of the failed desired revision.
		desired, err := a.RemoteConfigOffer()
		if err != nil || bytes.Equal(previous.LastFailedHash, desired.GetConfigHash()) {
			return nil
		}
	}

	a.Status.RemoteConfigStatus.LastFailedHash = cloneByteSlice(status.LastRemoteConfigHash)
	a.Status.RemoteConfigStatus.LastFailedError = status.ErrorMessage
	a.Status.RemoteConfigStatus.LastFailedAt = status.LastUpdatedAt

	return nil
}

// ReportConnectionSettingsStatus is a method to report the connection settings status of the agent.
func (a *Agent) ReportConnectionSettingsStatus(status *AgentConnectionSettingsStatus) error {
	if status == nil {
		return nil // No connection settings status to report
	}

	a.Status.ConnectionSettingsStatus = *status

	return nil
}

// ReportPackageStatuses is a method to report the package statuses of the agent.
func (a *Agent) ReportPackageStatuses(status *AgentPackageStatuses) error {
	if status == nil {
		return nil // No package statuses to report
	}

	a.Status.PackageStatuses = *status

	return nil
}

// ReportCustomCapabilities is a method to report the custom capabilities of the agent.
func (a *Agent) ReportCustomCapabilities(capabilities *AgentCustomCapabilities) error {
	if capabilities == nil {
		return nil // No custom capabilities to report
	}

	a.Metadata.CustomCapabilities = *capabilities

	return nil
}

// HasCustomCapability reports whether the agent has advertised the given OpAMP custom
// capability. The server must not send a custom_message for a capability the agent has
// not advertised, so this gate is checked before any outbound custom message.
func (a *Agent) HasCustomCapability(capability string) bool {
	return slices.Contains(a.Metadata.CustomCapabilities.Capabilities, capability)
}

// ReportAvailableComponents is a method to report the available components of the agent.
func (a *Agent) ReportAvailableComponents(availableComponents *AgentAvailableComponents) error {
	if availableComponents == nil {
		return nil // No available components to report
	}

	a.Status.AvailableComponents = *availableComponents

	return nil
}

// RecordLastReported updates the last communicated time and server of the agent.
func (a *Agent) RecordLastReported(by *Server, lastReportedAt time.Time, sequenceNum uint64) {
	if by != nil {
		a.Status.LastReportedTo = by.ID
	}

	a.Status.SequenceNum = sequenceNum
	a.Status.LastReportedAt = lastReportedAt
}

// RemoteConfigStatus is generated from agentToServer of OpAMP.
type RemoteConfigStatus int32

// RemoteConfigStatus constants.
const (
	// RemoteConfigStatusUnset means status is not set.
	RemoteConfigStatusUnset RemoteConfigStatus = 0
	// RemoteConfigStatusApplied means remote config has been applied.
	RemoteConfigStatusApplied RemoteConfigStatus = 1
	// RemoteConfigStatusApplying means remote config is being applied.
	RemoteConfigStatusApplying RemoteConfigStatus = 2
	// RemoteConfigStatusFailed means applying remote config failed.
	RemoteConfigStatusFailed RemoteConfigStatus = 3
)

// String returns the string representation of the status.
func (s RemoteConfigStatus) String() string {
	switch s {
	case RemoteConfigStatusUnset:
		return "UNSET"
	case RemoteConfigStatusApplied:
		return "APPLIED"
	case RemoteConfigStatusApplying:
		return "APPLYING"
	case RemoteConfigStatusFailed:
		return "FAILED"
	default:
		return fmt.Sprintf("UNKNOWN(%d)", int32(s))
	}
}

// UpdateLastCommunicationInfo updates the last communication info of the agent.
func (a *Agent) UpdateLastCommunicationInfo(now time.Time, connection *Connection) {
	a.Status.Connected = true

	a.Status.LastReportedAt = now
	if connection != nil {
		a.Status.ConnectionType = connection.Type
	} else {
		a.Status.ConnectionType = ConnectionTypeUnknown
	}
}

// IsRemoteConfigSupported checks if the agent supports remote configuration.
func (a *Agent) IsRemoteConfigSupported() bool {
	return a.Metadata.Capabilities.Has(agent.AgentCapabilityAcceptsRemoteConfig)
}

// HasRemoteConfig checks if the agent has remote configuration to apply.
func (a *Agent) HasRemoteConfig() bool {
	return a.IsRemoteConfigSupported() &&
		a.Spec.RemoteConfig != nil &&
		len(a.Spec.RemoteConfig.ConfigMap.ConfigMap) > 0
}

// HasAssignedRemoteConfig reports whether a remote config has been assigned to the agent's
// spec, regardless of whether the agent can actually accept it. Unlike HasRemoteConfig this
// does NOT require the AcceptsRemoteConfig capability — it is used to detect that something
// (e.g. an agent group) assigned a config that may never be deliverable.
func (a *Agent) HasAssignedRemoteConfig() bool {
	return a.Spec.RemoteConfig != nil && len(a.Spec.RemoteConfig.ConfigMap.ConfigMap) > 0
}

// SetCondition sets or updates a condition in the agent's status using the current wall
// clock. Prefer SetConditionAt from code that holds an injected clock.
func (a *Agent) SetCondition(
	conditionType AgentConditionType,
	status AgentConditionStatus,
	triggeredBy, message string,
) {
	a.SetConditionAt(conditionType, status, time.Now(), triggeredBy, message)
}

// SetConditionAt upserts a condition with an explicit timestamp. LastTransitionTime only
// advances when the status actually changes (standard condition semantics); Reason and
// Message are always refreshed so the latest detail — e.g. which agent group last changed
// the config — is visible even while the status holds steady.
func (a *Agent) SetConditionAt(
	conditionType AgentConditionType,
	status AgentConditionStatus,
	now time.Time,
	triggeredBy, message string,
) {
	for idx, condition := range a.Status.Conditions {
		if condition.Type != conditionType {
			continue
		}

		if condition.Status != status {
			a.Status.Conditions[idx].LastTransitionTime = now
		}

		a.Status.Conditions[idx].Status = status
		a.Status.Conditions[idx].Reason = triggeredBy
		a.Status.Conditions[idx].Message = message

		return
	}

	a.Status.Conditions = append(a.Status.Conditions, AgentCondition{
		Type:               conditionType,
		LastTransitionTime: now,
		Status:             status,
		Reason:             triggeredBy,
		Message:            message,
	})
}

// GetCondition returns the condition of the specified type.
func (a *Agent) GetCondition(conditionType AgentConditionType) *AgentCondition {
	for _, condition := range a.Status.Conditions {
		if condition.Type == conditionType {
			return &condition
		}
	}

	return nil
}

// IsConditionTrue checks if the specified condition type is true.
func (a *Agent) IsConditionTrue(conditionType AgentConditionType) bool {
	condition := a.GetCondition(conditionType)

	return condition != nil && condition.Status == AgentConditionStatusTrue
}

// MarkConnected marks the agent as connected and updates the connection condition.
func (a *Agent) MarkConnected(triggeredBy string) {
	a.Status.Connected = true
	a.Status.LastReportedAt = time.Now()
	a.SetCondition(AgentConditionTypeConnected, AgentConditionStatusTrue, triggeredBy, "Agent connected")
}

// MarkDisconnected marks the agent as disconnected and updates the connection condition.
func (a *Agent) MarkDisconnected(triggeredBy string) {
	a.Status.Connected = false
	a.SetCondition(AgentConditionTypeConnected, AgentConditionStatusFalse, triggeredBy, "Agent disconnected")
}

// RecordInstanceUIDConflict audits an InstanceUIDConflict event on the agent, always
// replacing any prior conflict condition so the recorded message reflects the most recent
// occurrence (SetCondition would skip refreshes when the status is unchanged).
func (a *Agent) RecordInstanceUIDConflict(
	now time.Time,
	oldInstanceUID, newInstanceUID uuid.UUID,
	conflictReason, triggeredBy string,
) {
	cond := AgentCondition{
		Type:               AgentConditionTypeInstanceUIDConflict,
		LastTransitionTime: now,
		Status:             AgentConditionStatusTrue,
		Reason:             triggeredBy,
		Message: fmt.Sprintf(
			"another agent attempted to use instanceUID %s; redirected to %s (reason: %s)",
			oldInstanceUID, newInstanceUID, conflictReason,
		),
	}

	for i, existing := range a.Status.Conditions {
		if existing.Type == cond.Type {
			a.Status.Conditions[i] = cond

			return
		}
	}

	a.Status.Conditions = append(a.Status.Conditions, cond)
}

// NewInstanceUID returns the new instance UID to inform the agent.
func (a *Agent) NewInstanceUID() []byte {
	if a.Spec.NewInstanceUID == uuid.Nil {
		return nil
	}

	return a.Spec.NewInstanceUID[:]
}

// HasNewInstanceUID checks if there is a new instance UID to inform the agent.
func (a *Agent) HasNewInstanceUID() bool {
	return a.Spec.NewInstanceUID != uuid.Nil
}

// HasNewPackages checks if there are new packages available for the agent.
func (a *Agent) HasNewPackages() bool {
	return a.Metadata.Capabilities.HasAcceptsPackages() &&
		a.Spec.PackagesAvailable != nil &&
		len(a.Spec.PackagesAvailable.Packages) > 0
}

// Clone creates a deep copy of the Agent.
// This is useful for caching to prevent callers from mutating cached data.
func (a *Agent) Clone() *Agent {
	if a == nil {
		return nil
	}

	clone := &Agent{
		Metadata: a.cloneMetadata(),
		Spec:     a.cloneSpec(),
		Status:   a.cloneStatus(),
	}

	return clone
}

func (a *Agent) cloneMetadata() AgentMetadata {
	metadata := AgentMetadata{
		InstanceUID:     a.Metadata.InstanceUID,
		Namespace:       a.Metadata.Namespace,
		InstallationUID: a.Metadata.InstallationUID,
		NamespaceUID:    a.Metadata.NamespaceUID,
		ResourceVersion: a.Metadata.ResourceVersion,
		Description:     a.cloneDescription(),
		Capabilities:    a.Metadata.Capabilities,
		CustomCapabilities: AgentCustomCapabilities{
			Capabilities: cloneStringSlice(a.Metadata.CustomCapabilities.Capabilities),
		},
	}

	return metadata
}

func (a *Agent) cloneDescription() agent.Description {
	return agent.Description{
		IdentifyingAttributes:    maps.Clone(a.Metadata.Description.IdentifyingAttributes),
		NonIdentifyingAttributes: maps.Clone(a.Metadata.Description.NonIdentifyingAttributes),
	}
}

func (a *Agent) cloneSpec() AgentSpec {
	spec := AgentSpec{
		NewInstanceUID:    a.Spec.NewInstanceUID,
		RestartInfo:       a.cloneRestartInfo(),
		ConnectionInfo:    a.cloneConnectionInfo(),
		RemoteConfig:      a.cloneRemoteConfig(),
		PackagesAvailable: a.clonePackagesAvailable(),
	}

	return spec
}

func (a *Agent) cloneRestartInfo() *AgentRestartInfo {
	if a.Spec.RestartInfo == nil {
		return nil
	}

	return &AgentRestartInfo{
		RequiredRestartedAt: a.Spec.RestartInfo.RequiredRestartedAt,
	}
}

func (a *Agent) cloneConnectionInfo() *ConnectionInfo {
	if a.Spec.ConnectionInfo == nil {
		return nil
	}

	return &ConnectionInfo{
		Hash:             cloneByteSlice(a.Spec.ConnectionInfo.Hash),
		opamp:            cloneOpAMPConnectionSettings(a.Spec.ConnectionInfo.opamp),
		ownMetrics:       cloneTelemetryConnectionSettings(a.Spec.ConnectionInfo.ownMetrics),
		ownLogs:          cloneTelemetryConnectionSettings(a.Spec.ConnectionInfo.ownLogs),
		ownTraces:        cloneTelemetryConnectionSettings(a.Spec.ConnectionInfo.ownTraces),
		otherConnections: cloneOtherConnections(a.Spec.ConnectionInfo.otherConnections),
	}
}

func cloneOpAMPConnectionSettings(settings *AgentOpAMPConnectionSettings) *AgentOpAMPConnectionSettings {
	if settings == nil {
		return nil
	}

	return &AgentOpAMPConnectionSettings{
		DestinationEndpoint: settings.DestinationEndpoint,
		Headers:             cloneHeaders(settings.Headers),
		Certificate:         cloneCertificate(settings.Certificate),
	}
}

func cloneTelemetryConnectionSettings(settings *AgentTelemetryConnectionSettings) *AgentTelemetryConnectionSettings {
	if settings == nil {
		return nil
	}

	return &AgentTelemetryConnectionSettings{
		DestinationEndpoint: settings.DestinationEndpoint,
		Headers:             cloneHeaders(settings.Headers),
		Certificate:         cloneCertificate(settings.Certificate),
	}
}

func cloneOtherConnections(
	connections map[string]AgentOtherConnectionSettings,
) map[string]AgentOtherConnectionSettings {
	if connections == nil {
		return nil
	}

	clone := make(map[string]AgentOtherConnectionSettings, len(connections))
	for name, conn := range connections {
		clone[name] = AgentOtherConnectionSettings{
			DestinationEndpoint: conn.DestinationEndpoint,
			Headers:             cloneHeaders(conn.Headers),
			Certificate:         cloneCertificate(conn.Certificate),
		}
	}

	return clone
}

func cloneHeaders(headers map[string][]string) map[string][]string {
	if headers == nil {
		return nil
	}

	clone := make(map[string][]string, len(headers))
	for key, values := range headers {
		clone[key] = cloneStringSlice(values)
	}

	return clone
}

func cloneCertificate(cert *AgentCertificate) *AgentCertificate {
	if cert == nil {
		return nil
	}

	return &AgentCertificate{
		Cert:       cloneByteSlice(cert.Cert),
		PrivateKey: cloneByteSlice(cert.PrivateKey),
		CaCert:     cloneByteSlice(cert.CaCert),
	}
}

func (a *Agent) cloneRemoteConfig() *AgentSpecRemoteConfig {
	if a.Spec.RemoteConfig == nil {
		return nil
	}

	configMap := make(map[string]AgentConfigFile, len(a.Spec.RemoteConfig.ConfigMap.ConfigMap))
	for k, v := range a.Spec.RemoteConfig.ConfigMap.ConfigMap {
		configMap[k] = AgentConfigFile{
			Body:        cloneByteSlice(v.Body),
			ContentType: v.ContentType,
		}
	}

	return &AgentSpecRemoteConfig{
		ConfigMap: AgentConfigMap{
			ConfigMap: configMap,
		},
	}
}

func (a *Agent) clonePackagesAvailable() *AgentSpecPackage {
	if a.Spec.PackagesAvailable == nil {
		return nil
	}

	return &AgentSpecPackage{
		Packages: cloneStringSlice(a.Spec.PackagesAvailable.Packages),
	}
}

func (a *Agent) cloneStatus() AgentStatus {
	return AgentStatus{
		ActiveClientCertificateHash: cloneByteSlice(a.Status.ActiveClientCertificateHash),
		RemoteConfigStatus:          a.cloneRemoteConfigStatus(),
		ConnectionSettingsStatus:    a.cloneConnectionSettingsStatus(),
		EffectiveConfig:             a.cloneEffectiveConfig(),
		PackageStatuses:             a.clonePackageStatuses(),
		ComponentHealth:             a.cloneComponentHealth(a.Status.ComponentHealth),
		HealthReported:              a.Status.HealthReported,
		AvailableComponents:         a.cloneAvailableComponents(),
		Conditions:                  a.cloneConditions(),
		Connected:                   a.Status.Connected,
		ConnectionType:              a.Status.ConnectionType,
		SequenceNum:                 a.Status.SequenceNum,
		LastReportedAt:              a.Status.LastReportedAt,
		LastReportedTo:              a.Status.LastReportedTo,
	}
}

func (a *Agent) cloneRemoteConfigStatus() AgentRemoteConfigStatus {
	return AgentRemoteConfigStatus{
		LastRemoteConfigHash: cloneByteSlice(a.Status.RemoteConfigStatus.LastRemoteConfigHash),
		LastFailedHash:       cloneByteSlice(a.Status.RemoteConfigStatus.LastFailedHash),
		LastFailedError:      a.Status.RemoteConfigStatus.LastFailedError,
		LastFailedAt:         a.Status.RemoteConfigStatus.LastFailedAt,
		Status:               a.Status.RemoteConfigStatus.Status,
		ErrorMessage:         a.Status.RemoteConfigStatus.ErrorMessage,
		LastUpdatedAt:        a.Status.RemoteConfigStatus.LastUpdatedAt,
	}
}

func (a *Agent) cloneConnectionSettingsStatus() AgentConnectionSettingsStatus {
	return AgentConnectionSettingsStatus{
		LastConnectionSettingsHash: cloneByteSlice(a.Status.ConnectionSettingsStatus.LastConnectionSettingsHash),
		Status:                     a.Status.ConnectionSettingsStatus.Status,
		ErrorMessage:               a.Status.ConnectionSettingsStatus.ErrorMessage,
	}
}

func (a *Agent) cloneEffectiveConfig() AgentEffectiveConfig {
	configMap := make(map[string]AgentConfigFile, len(a.Status.EffectiveConfig.ConfigMap.ConfigMap))
	for k, v := range a.Status.EffectiveConfig.ConfigMap.ConfigMap {
		configMap[k] = AgentConfigFile{
			Body:        cloneByteSlice(v.Body),
			ContentType: v.ContentType,
		}
	}

	return AgentEffectiveConfig{
		ConfigMap: AgentConfigMap{
			ConfigMap: configMap,
		},
	}
}

func (a *Agent) clonePackageStatuses() AgentPackageStatuses {
	packages := make(map[string]AgentPackageStatusEntry, len(a.Status.PackageStatuses.Packages))
	for name, status := range a.Status.PackageStatuses.Packages {
		packages[name] = AgentPackageStatusEntry{
			Name:                 status.Name,
			AgentHasVersion:      status.AgentHasVersion,
			AgentHasHash:         cloneByteSlice(status.AgentHasHash),
			ServerOfferedVersion: status.ServerOfferedVersion,
			Status:               status.Status,
			ErrorMessage:         status.ErrorMessage,
		}
	}

	return AgentPackageStatuses{
		Packages:                     packages,
		ServerProvidedAllPackgesHash: cloneByteSlice(a.Status.PackageStatuses.ServerProvidedAllPackgesHash),
		ErrorMessage:                 a.Status.PackageStatuses.ErrorMessage,
	}
}

func (a *Agent) cloneComponentHealth(health AgentComponentHealth) AgentComponentHealth {
	componentHealthMap := make(map[string]AgentComponentHealth, len(health.ComponentHealthMap))
	for name, subHealth := range health.ComponentHealthMap {
		componentHealthMap[name] = a.cloneComponentHealth(subHealth)
	}

	return AgentComponentHealth{
		Healthy:            health.Healthy,
		StartTime:          health.StartTime,
		LastError:          health.LastError,
		Status:             health.Status,
		StatusTime:         health.StatusTime,
		ComponentHealthMap: componentHealthMap,
	}
}

func (a *Agent) cloneAvailableComponents() AgentAvailableComponents {
	return AgentAvailableComponents{
		Components: cloneComponentDetails(a.Status.AvailableComponents.Components),
		Hash:       cloneByteSlice(a.Status.AvailableComponents.Hash),
	}
}

func cloneComponentDetails(components map[string]ComponentDetails) map[string]ComponentDetails {
	if components == nil {
		return nil
	}

	clone := make(map[string]ComponentDetails, len(components))
	for name, details := range components {
		clone[name] = ComponentDetails{
			Metadata:        maps.Clone(details.Metadata),
			SubComponentMap: cloneComponentDetails(details.SubComponentMap),
		}
	}

	return clone
}

func (a *Agent) cloneConditions() []AgentCondition {
	if a.Status.Conditions == nil {
		return nil
	}

	conditions := make([]AgentCondition, len(a.Status.Conditions))
	copy(conditions, a.Status.Conditions)

	return conditions
}

func cloneByteSlice(data []byte) []byte {
	if data == nil {
		return nil
	}

	clone := make([]byte, len(data))
	copy(clone, data)

	return clone
}

func cloneStringSlice(slice []string) []string {
	if slice == nil {
		return nil
	}

	clone := make([]string, len(slice))
	copy(clone, slice)

	return clone
}
