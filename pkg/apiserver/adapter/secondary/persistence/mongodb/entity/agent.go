package entity

import (
	"time"

	"github.com/google/uuid"
	"github.com/samber/lo"
	"github.com/samber/mo"
	"go.mongodb.org/mongo-driver/v2/bson"

	agentmodel "github.com/minuk-dev/opampcommander/pkg/apiserver/domain/agent"
	"github.com/minuk-dev/opampcommander/pkg/apiserver/domain/agent/agent"
)

const (
	// AgentKeyFieldName is the field name used as the key for Agent entities in MongoDB.
	AgentKeyFieldName string = "metadata.instanceUid"

	// IdentifyingAttributesFieldName is the field name for identifying attributes in MongoDB.
	// It is indexed for efficient querying.
	IdentifyingAttributesFieldName string = "metadata.description.identifyingAttributes"
	// NonIdentifyingAttributesFieldName is the field name for non-identifying attributes in MongoDB.
	// It is indexed for efficient querying.
	NonIdentifyingAttributesFieldName string = "metadata.description.nonIdentifyingAttributes"
)

// Agent is a struct that represents the MongoDB entity for an Agent.
type Agent struct {
	Common `bson:",inline"`

	Metadata AgentMetadata `bson:"metadata"`
	Spec     AgentSpec     `bson:"spec"`
	Status   AgentStatus   `bson:"status"`
}

// AgentMetadata represents the metadata of an agent.
type AgentMetadata struct {
	InstanceUID        bson.Binary              `bson:"instanceUid"`
	InstanceUIDString  string                   `bson:"instanceUidString"` // String representation for searching
	Namespace          string                   `bson:"namespace"`
	InstallationUID    string                   `bson:"installationUID,omitempty"`
	NamespaceUID       string                   `bson:"namespaceUID,omitempty"`
	ResourceVersion    int64                    `bson:"resourceVersion"` // Optimistic-concurrency token
	Capabilities       *AgentCapabilities       `bson:"capabilities,omitempty"`
	Description        *AgentDescription        `bson:"description,omitempty"`
	CustomCapabilities *AgentCustomCapabilities `bson:"customCapabilities,omitempty"`
}

// AgentSpec represents the desired specification of an agent.
type AgentSpec struct {
	NewInstanceUID      *bson.Binary           `bson:"newInstanceUID,omitempty"`
	RemoteConfig        *AgentSpecRemoteConfig `bson:"remoteConfig,omitempty"`
	ConnectionInfo      *AgentConnectionInfo   `bson:"connectionInfo,omitempty"`
	RequiredRestartedAt bson.DateTime          `bson:"requiredRestartedAt,omitempty"`
}

// AgentConnectionInfo stores the resolved offer, including certificate material,
// so a reconnect or a different server can repeat the same offer.
type AgentConnectionInfo struct {
	OpAMP            *agentmodel.AgentOpAMPConnectionSettings           `bson:"opamp,omitempty"`
	OwnMetrics       *agentmodel.AgentTelemetryConnectionSettings       `bson:"ownMetrics,omitempty"`
	OwnLogs          *agentmodel.AgentTelemetryConnectionSettings       `bson:"ownLogs,omitempty"`
	OwnTraces        *agentmodel.AgentTelemetryConnectionSettings       `bson:"ownTraces,omitempty"`
	OtherConnections map[string]agentmodel.AgentOtherConnectionSettings `bson:"otherConnections"`
}

// ToDomain reconstructs the connection offer and its content hash.
func (info *AgentConnectionInfo) ToDomain() *agentmodel.ConnectionInfo {
	if info == nil {
		return nil
	}

	connectionInfo, err := agentmodel.NewConnectionInfo(
		info.OpAMP, info.OwnMetrics, info.OwnLogs, info.OwnTraces, info.OtherConnections,
	)
	if err != nil {
		return nil
	}

	return connectionInfo
}

// AgentConnectionInfoFromDomain preserves the resolved connection offer.
func AgentConnectionInfoFromDomain(info *agentmodel.ConnectionInfo) *AgentConnectionInfo {
	if info == nil {
		return nil
	}

	return &AgentConnectionInfo{
		OpAMP:            info.OpAMP(),
		OwnMetrics:       info.OwnMetrics(),
		OwnLogs:          info.OwnLogs(),
		OwnTraces:        info.OwnTraces(),
		OtherConnections: info.OtherConnections(),
	}
}

// AgentStatus represents the current status of an agent.
type AgentStatus struct {
	ActiveClientCertificateHash []byte                         `bson:"activeClientCertificateHash,omitempty"`
	EffectiveConfig             *AgentEffectiveConfig          `bson:"effectiveConfig,omitempty"`
	PackageStatuses             *AgentPackageStatuses          `bson:"packageStatuses,omitempty"`
	ComponentHealth             *AgentComponentHealth          `bson:"componentHealth,omitempty"`
	HealthReported              bool                           `bson:"healthReported,omitempty"`
	AvailableComponents         *AgentAvailableComponents      `bson:"availableComponents,omitempty"`
	RemoteConfigStatus          *AgentRemoteConfigStatus       `bson:"remoteConfigStatus,omitempty"`
	ConnectionSettingsStatus    *AgentConnectionSettingsStatus `bson:"connectionSettingsStatus,omitempty"`
	// Conditions stores agent conditions for informational purposes only.
	// WARNING: Do NOT use Conditions for MongoDB queries or aggregations.
	// The Conditions field can be null which causes MongoDB aggregation errors.
	// Use the following indexed fields instead:
	// - Connected (bool): for connection status queries
	// - ComponentHealth.Healthy (bool): for health status queries
	Conditions         []AgentCondition `bson:"conditions,omitempty"`
	Connected          bool             `bson:"connected,omitempty"`
	ConnectionType     string           `bson:"connectionType,omitempty"`
	SequenceNum        uint64           `bson:"sequenceNum,omitempty"`
	LastCommunicatedAt bson.DateTime    `bson:"lastCommunicatedAt,omitempty"`
	LastCommunicatedTo string           `bson:"lastCommunicatedTo,omitempty"`
}

// AgentConnectionSettingsStatus is the persisted application report.
type AgentConnectionSettingsStatus struct {
	LastConnectionSettingsHash []byte                              `bson:"lastConnectionSettingsHash,omitempty"`
	Status                     agentmodel.ConnectionSettingsStatus `bson:"status"`
	ErrorMessage               string                              `bson:"errorMessage,omitempty"`
}

// ToDomain maps the persisted application report to the domain.
func (status *AgentConnectionSettingsStatus) ToDomain() agentmodel.AgentConnectionSettingsStatus {
	if status == nil {
		return agentmodel.AgentConnectionSettingsStatus{}
	}

	return agentmodel.AgentConnectionSettingsStatus{
		LastConnectionSettingsHash: status.LastConnectionSettingsHash,
		Status:                     status.Status,
		ErrorMessage:               status.ErrorMessage,
	}
}

// AgentCondition represents a condition of an agent in MongoDB.
type AgentCondition struct {
	Type               string        `bson:"type"`
	LastTransitionTime bson.DateTime `bson:"lastTransitionTime"`
	Status             string        `bson:"status"`
	Reason             string        `bson:"reason"`
	Message            string        `bson:"message,omitempty"`
}

// AgentDescription is a struct to manage agent description.
type AgentDescription struct {
	IdentifyingAttributes    KeyValuePairs `bson:"identifyingAttributes,omitempty"`
	NonIdentifyingAttributes KeyValuePairs `bson:"nonIdentifyingAttributes,omitempty"`
}

// KeyValuePair is a struct to manage key-value pairs.
type KeyValuePair struct {
	Key   string `bson:"key"`
	Value string `bson:"value"`
}

// KeyValuePairs is a slice of KeyValuePair.
type KeyValuePairs []KeyValuePair

// ToMap converts KeyValuePairs to a map.
func (kvs KeyValuePairs) ToMap() map[string]string {
	m := make(map[string]string, len(kvs))
	for _, kv := range kvs {
		m[kv.Key] = kv.Value
	}

	return m
}

// MapToKeyValuePairs converts a map to KeyValuePairs.
func MapToKeyValuePairs(input map[string]string) KeyValuePairs {
	if input == nil {
		return nil
	}

	kvs := make(KeyValuePairs, 0, len(input))
	for k, v := range input {
		kvs = append(kvs, KeyValuePair{
			Key:   k,
			Value: v,
		})
	}

	return kvs
}

// AgentComponentHealth is a struct to manage component health.
type AgentComponentHealth struct {
	Healthy             bool                            `bson:"healthy"`
	StartTimeUnixMilli  int64                           `bson:"startTimeUnixMilli"`
	LastError           string                          `bson:"lastError"`
	Status              string                          `bson:"status"`
	StatusTimeUnixMilli int64                           `bson:"statusTimeUnixMilli"`
	ComponentHealthMap  map[string]AgentComponentHealth `bson:"componentHealthMap,omitempty"`
}

// AgentCapabilities is a bitmask of capabilities that the Agent supports.
type AgentCapabilities uint64

// AgentEffectiveConfig is a struct to manage effective config.
type AgentEffectiveConfig struct {
	ConfigMap AgentConfigMap `bson:"configMap"`
}

// AgentConfigMap is a struct to manage config map.
type AgentConfigMap struct {
	ConfigMap map[string]AgentConfigFile `bson:"configMap,omitempty"`
}

// AgentConfigFile is a struct to manage config file.
type AgentConfigFile struct {
	Body        bson.Binary `bson:"body"`
	ContentType string      `bson:"contentType"`
}

// AgentSpecRemoteConfig stores the remote config files materialised onto the agent's spec.
// Both name and content (Body/ContentType) are persisted so the next OpAMP response can
// reproduce the AgentRemoteConfig message even after a cache miss or server restart.
//
// LegacyRemoteConfig holds the names-only array used by the pre-content schema. We still
// decode it so existing documents are not silently emptied on first read after upgrade —
// the names become placeholders so AgentGroup reconcile knows what to re-resolve.
// New writes only populate ConfigMap; LegacyRemoteConfig has `omitempty` so it never
// persists once a fresh write happens.
type AgentSpecRemoteConfig struct {
	ConfigMap          map[string]AgentConfigFile `bson:"configMap,omitempty"`
	LegacyRemoteConfig []string                   `bson:"remoteConfig,omitempty"`
}

// AgentRemoteConfigData is a struct to manage remote config data.
type AgentRemoteConfigData struct {
	Key                bson.Binary                 `bson:"key"`
	Status             AgentRemoteConfigStatusEnum `bson:"status"`
	Config             bson.Binary                 `bson:"config"`
	LastUpdatedAtMilli int64                       `bson:"lastUpdatedAtMilli"`
}

// AgentRemoteConfigSub is a struct to manage remote config status with key.
type AgentRemoteConfigSub struct {
	Key   bson.Binary                 `bson:"key"`
	Value AgentRemoteConfigStatusEnum `bson:"value"`
}

// AgentRemoteConfigStatusEnum is an enum that represents the status of the remote config.
type AgentRemoteConfigStatusEnum int32

// AgentRemoteConfigStatus represents the status of remote config in MongoDB.
type AgentRemoteConfigStatus struct {
	LastFailedHash       []byte                      `bson:"lastFailedHash,omitempty"`
	LastFailedError      string                      `bson:"lastFailedError,omitempty"`
	LastFailedAt         time.Time                   `bson:"lastFailedAt,omitempty"`
	LastUpdatedAt        time.Time                   `bson:"lastUpdatedAt,omitempty"`
	LastRemoteConfigHash *bson.Binary                `bson:"lastRemoteConfigHash,omitempty"`
	Status               AgentRemoteConfigStatusEnum `bson:"status"`
	ErrorMessage         string                      `bson:"errorMessage,omitempty"`
}

// AgentPackageStatuses is a map of package statuses.
type AgentPackageStatuses struct {
	Packages                     map[string]AgentPackageStatus `bson:"packages"`
	ServerProvidedAllPackgesHash bson.Binary                   `bson:"serverProvidedAllPackgesHash"`
	ErrorMessage                 string                        `bson:"errorMessage"`
}

// AgentPackageStatus is a status of a package.
type AgentPackageStatus struct {
	Name                 string                 `bson:"name"`
	AgentHasVersion      string                 `bson:"agentHasVersion"`
	AgentHasHash         bson.Binary            `bson:"agentHasHash"`
	ServerOfferedVersion string                 `bson:"serverOfferedVersion"`
	Status               AgentPackageStatusEnum `bson:"status"`
	ErrorMessage         string                 `bson:"errorMessage"`
}

// AgentPackageStatusEnum is an enum that represents the status of a package.
type AgentPackageStatusEnum int32

// AgentCustomCapabilities is a custom capabilities of the agent.
type AgentCustomCapabilities struct {
	Capabilities []string `bson:"capabilities"`
}

// AgentAvailableComponents is a map of available components.
type AgentAvailableComponents struct {
	Components map[string]ComponentDetails `bson:"components"`
	Hash       bson.Binary                 `bson:"hash"`
}

// ComponentDetails is a details of a component.
type ComponentDetails struct {
	Metadata        map[string]string           `bson:"metadata"`
	SubComponentMap map[string]ComponentDetails `bson:"subComponentMap"`
}

// ToDomain converts the Agent to domain model.
func (a *Agent) ToDomain() *agentmodel.Agent {
	return &agentmodel.Agent{
		Metadata: a.Metadata.ToDmain(),
		Spec:     a.Spec.ToDomain(),
		Status:   a.Status.ToDomain(),
	}
}

// ToDmain converts the AgentMetadata to domain model.
func (metadata *AgentMetadata) ToDmain() agentmodel.AgentMetadata {
	return agentmodel.AgentMetadata{
		InstanceUID:     uuid.UUID(metadata.InstanceUID.Data),
		Namespace:       metadata.Namespace,
		InstallationUID: metadata.InstallationUID,
		NamespaceUID:    metadata.NamespaceUID,
		ResourceVersion: metadata.ResourceVersion,
		//exhaustruct:ignore
		Description:  mo.PointerToOption(metadata.Description.ToDomain()).OrElse(agent.Description{}),
		Capabilities: mo.PointerToOption(metadata.Capabilities.ToDomain()).OrElse(agent.Capabilities(0)),
		//exhaustruct:ignore
		CustomCapabilities: mo.PointerToOption(metadata.CustomCapabilities.ToDomain()).
			OrElse(agentmodel.AgentCustomCapabilities{}),
	}
}

// ToDomain converts the AgentSpec to domain model.
func (spec *AgentSpec) ToDomain() agentmodel.AgentSpec {
	var uid uuid.UUID

	const uuidSize = 16

	if spec.NewInstanceUID != nil && len(spec.NewInstanceUID.Data) == uuidSize {
		copy(uid[:], spec.NewInstanceUID.Data)
	}

	//exhaustruct:ignore
	agentSpec := agentmodel.AgentSpec{}
	agentSpec.NewInstanceUID = uid

	agentSpec.RestartInfo = &agentmodel.AgentRestartInfo{
		RequiredRestartedAt: time.Time{},
	}
	if spec.RequiredRestartedAt != 0 {
		agentSpec.RestartInfo.RequiredRestartedAt = spec.RequiredRestartedAt.Time()
	}

	agentSpec.ConnectionInfo = spec.ConnectionInfo.ToDomain()
	agentSpec.RemoteConfig = spec.RemoteConfig.ToDomainPtr()

	return agentSpec
}

// ToDomain converts the AgentStatus to domain model.
func (status *AgentStatus) ToDomain() agentmodel.AgentStatus {
	conditions := make([]agentmodel.AgentCondition, len(status.Conditions))
	for i, condition := range status.Conditions {
		conditions[i] = agentmodel.AgentCondition{
			Type:               agentmodel.AgentConditionType(condition.Type),
			LastTransitionTime: condition.LastTransitionTime.Time(),
			Status:             agentmodel.AgentConditionStatus(condition.Status),
			Reason:             condition.Reason,
			Message:            condition.Message,
		}
	}
	//exhaustruct:ignore

	return agentmodel.AgentStatus{
		ActiveClientCertificateHash: status.ActiveClientCertificateHash,
		HealthReported:              status.HealthReported,
		EffectiveConfig: mo.PointerToOption(status.EffectiveConfig.ToDomain()).OrElse(
			//exhaustruct:ignore
			agentmodel.AgentEffectiveConfig{},
		),
		PackageStatuses: mo.PointerToOption(status.PackageStatuses.ToDomain()).OrElse(
			//exhaustruct:ignore
			agentmodel.AgentPackageStatuses{},
		),
		ComponentHealth: mo.PointerToOption(status.ComponentHealth.ToDomain()).OrElse(
			//exhaustruct:ignore
			agentmodel.AgentComponentHealth{},
		),
		AvailableComponents: mo.PointerToOption(status.AvailableComponents.ToDomain()).OrElse(
			//exhaustruct:ignore
			agentmodel.AgentAvailableComponents{},
		),
		RemoteConfigStatus: func() agentmodel.AgentRemoteConfigStatus {
			if status.RemoteConfigStatus == nil {
				return agentmodel.AgentRemoteConfigStatus{
					LastRemoteConfigHash: nil,
					LastFailedHash:       nil,
					LastFailedError:      "",
					LastFailedAt:         time.Time{},
					Status:               agentmodel.RemoteConfigStatusUnset,
					ErrorMessage:         "",
					LastUpdatedAt:        time.Time{},
				}
			}

			return status.RemoteConfigStatus.ToDomain()
		}(),
		ConnectionSettingsStatus: status.ConnectionSettingsStatus.ToDomain(),
		Conditions:               conditions,
		Connected:                status.Connected,
		ConnectionType:           agentmodel.ConnectionTypeFromString(status.ConnectionType),
		SequenceNum:              status.SequenceNum,
		LastReportedAt:           status.LastCommunicatedAt.Time(),
		LastReportedTo:           status.LastCommunicatedTo,
	}
}

// ToDomain converts the AgentCapabilities to domain model.
func (ac *AgentCapabilities) ToDomain() *agent.Capabilities {
	if ac == nil {
		return nil
	}

	return (*agent.Capabilities)(ac)
}

// ToDomain converts the AgentDescription to domain model.
func (ad *AgentDescription) ToDomain() *agent.Description {
	if ad == nil {
		return nil
	}

	return &agent.Description{
		IdentifyingAttributes:    ad.IdentifyingAttributes.ToMap(),
		NonIdentifyingAttributes: ad.NonIdentifyingAttributes.ToMap(),
	}
}

// ToDomain converts the AgentEffectiveConfig to domain model.
func (ae *AgentEffectiveConfig) ToDomain() *agentmodel.AgentEffectiveConfig {
	if ae == nil {
		return nil
	}

	return &agentmodel.AgentEffectiveConfig{
		ConfigMap: agentmodel.AgentConfigMap{
			ConfigMap: lo.MapValues(ae.ConfigMap.ConfigMap, func(acf AgentConfigFile, _ string) agentmodel.AgentConfigFile {
				return agentmodel.AgentConfigFile{
					Body:        acf.Body.Data,
					ContentType: acf.ContentType,
				}
			}),
		},
	}
}

// ToDomain converts the AgentPackageStatuses to domain model.
func (ap *AgentPackageStatuses) ToDomain() *agentmodel.AgentPackageStatuses {
	if ap == nil {
		return nil
	}

	return &agentmodel.AgentPackageStatuses{
		Packages: lo.MapValues(ap.Packages, func(aps AgentPackageStatus, _ string) agentmodel.AgentPackageStatusEntry {
			return agentmodel.AgentPackageStatusEntry{
				Name:                 aps.Name,
				AgentHasVersion:      aps.AgentHasVersion,
				AgentHasHash:         aps.AgentHasHash.Data,
				ServerOfferedVersion: aps.ServerOfferedVersion,
				Status:               agentmodel.AgentPackageStatusEnum(aps.Status),
				ErrorMessage:         aps.ErrorMessage,
			}
		}),
		ServerProvidedAllPackgesHash: ap.ServerProvidedAllPackgesHash.Data,
		ErrorMessage:                 ap.ErrorMessage,
	}
}

// ToDomain converts the AgentComponentHealth to domain model.
func (ach *AgentComponentHealth) ToDomain() *agentmodel.AgentComponentHealth {
	if ach == nil {
		return nil
	}

	return &agentmodel.AgentComponentHealth{
		Healthy:    ach.Healthy,
		StartTime:  time.UnixMilli(ach.StartTimeUnixMilli),
		LastError:  ach.LastError,
		Status:     ach.Status,
		StatusTime: time.UnixMilli(ach.StatusTimeUnixMilli),
		ComponentHealthMap: lo.MapValues(ach.ComponentHealthMap,
			func(ach AgentComponentHealth, _ string) agentmodel.AgentComponentHealth {
				return *ach.ToDomain()
			}),
	}
}

// ToDomain converts the AgentSpecRemoteConfig to domain model.
func (asrc *AgentSpecRemoteConfig) ToDomain() agentmodel.AgentSpecRemoteConfig {
	if asrc == nil || (len(asrc.ConfigMap) == 0 && len(asrc.LegacyRemoteConfig) == 0) {
		return agentmodel.AgentSpecRemoteConfig{
			ConfigMap: agentmodel.AgentConfigMap{
				ConfigMap: nil,
			},
		}
	}

	configMap := asrc.buildDomainConfigMap()

	return agentmodel.AgentSpecRemoteConfig{
		ConfigMap: agentmodel.AgentConfigMap{
			ConfigMap: configMap,
		},
	}
}

// ToDomainPtr converts the AgentSpecRemoteConfig to domain model pointer.
func (asrc *AgentSpecRemoteConfig) ToDomainPtr() *agentmodel.AgentSpecRemoteConfig {
	if asrc == nil || (len(asrc.ConfigMap) == 0 && len(asrc.LegacyRemoteConfig) == 0) {
		return nil
	}

	configMap := asrc.buildDomainConfigMap()

	return &agentmodel.AgentSpecRemoteConfig{
		ConfigMap: agentmodel.AgentConfigMap{
			ConfigMap: configMap,
		},
	}
}

// buildDomainConfigMap merges the new content-bearing ConfigMap with the legacy
// names-only array. Legacy names appear as empty placeholders; the AgentGroup
// reconcile loop sees the key set, recognises this agent as in-scope, and rewrites
// the spec with full content on the next pass. The reconcile loop's "skip when
// fingerprint unchanged" guard intentionally does not engage here because the
// before/after content differs (nil placeholders vs. real bytes).
func (asrc *AgentSpecRemoteConfig) buildDomainConfigMap() map[string]agentmodel.AgentConfigFile {
	configMap := make(map[string]agentmodel.AgentConfigFile, len(asrc.ConfigMap)+len(asrc.LegacyRemoteConfig))

	for _, name := range asrc.LegacyRemoteConfig {
		configMap[name] = agentmodel.AgentConfigFile{
			Body:        nil,
			ContentType: "",
		}
	}

	// New-shape entries win over legacy placeholders for the same name.
	for name, file := range asrc.ConfigMap {
		configMap[name] = agentmodel.AgentConfigFile{
			Body:        file.Body.Data,
			ContentType: file.ContentType,
		}
	}

	return configMap
}

// ToDomain converts the AgentCustomCapabilities to domain model.
func (acc *AgentCustomCapabilities) ToDomain() *agentmodel.AgentCustomCapabilities {
	if acc == nil {
		return nil
	}

	return &agentmodel.AgentCustomCapabilities{
		Capabilities: acc.Capabilities,
	}
}

// ToDomain converts the AgentAvailableComponents to domain model.
func (avv *AgentAvailableComponents) ToDomain() *agentmodel.AgentAvailableComponents {
	if avv == nil {
		return nil
	}

	return &agentmodel.AgentAvailableComponents{
		Components: lo.MapValues(avv.Components,
			func(component ComponentDetails, _ string) agentmodel.ComponentDetails {
				return *component.ToDomain()
			}),
		Hash: avv.Hash.Data,
	}
}

// ToDomain converts the ComponentDetails to domain model.
func (cd *ComponentDetails) ToDomain() *agentmodel.ComponentDetails {
	if cd == nil {
		return nil
	}

	return &agentmodel.ComponentDetails{
		Metadata: cd.Metadata,
		SubComponentMap: lo.MapValues(cd.SubComponentMap,
			func(subComp ComponentDetails, _ string) agentmodel.ComponentDetails {
				return *subComp.ToDomain()
			}),
	}
}

// AgentFromDomain converts domain model to persistence model.
func AgentFromDomain(agent *agentmodel.Agent) *Agent {
	var newInstanceUID *bson.Binary
	if agent.Spec.NewInstanceUID != uuid.Nil {
		newInstanceUID = &bson.Binary{
			Subtype: bson.TypeBinaryUUID,
			Data:    agent.Spec.NewInstanceUID[:],
		}
	}

	return &Agent{
		Common: Common{
			Version: VersionV1,
			ID:      nil, // ID will be set by MongoDB
		},
		Metadata: AgentMetadata{
			InstanceUID: bson.Binary{
				Subtype: bson.TypeBinaryUUID,
				Data:    agent.Metadata.InstanceUID[:],
			},
			InstanceUIDString:  agent.Metadata.InstanceUID.String(),
			Namespace:          agent.Metadata.Namespace,
			InstallationUID:    agent.Metadata.InstallationUID,
			NamespaceUID:       agent.Metadata.NamespaceUID,
			ResourceVersion:    agent.Metadata.ResourceVersion,
			Capabilities:       AgentCapabilitiesFromDomain(&agent.Metadata.Capabilities),
			Description:        AgentDescriptionFromDomain(&agent.Metadata.Description),
			CustomCapabilities: AgentCustomCapabilitiesFromDomain(&agent.Metadata.CustomCapabilities),
		},
		Spec: AgentSpec{
			NewInstanceUID:      newInstanceUID,
			RemoteConfig:        AgentSpecRemoteConfigFromDomain(agent.Spec.RemoteConfig),
			ConnectionInfo:      AgentConnectionInfoFromDomain(agent.Spec.ConnectionInfo),
			RequiredRestartedAt: agentRestartInfoToBsonDateTime(agent.Spec.RestartInfo),
		},
		Status: AgentStatus{
			ActiveClientCertificateHash: agent.Status.ActiveClientCertificateHash,
			EffectiveConfig:             AgentEffectiveConfigFromDomain(&agent.Status.EffectiveConfig),
			PackageStatuses:             AgentPackageStatusesFromDomain(&agent.Status.PackageStatuses),
			ComponentHealth:             AgentComponentHealthFromDomain(&agent.Status.ComponentHealth),
			HealthReported:              agent.Status.HealthReported,
			AvailableComponents:         AgentAvailableComponentsFromDomain(&agent.Status.AvailableComponents),
			RemoteConfigStatus:          AgentRemoteConfigStatusFromDomain(&agent.Status.RemoteConfigStatus),
			ConnectionSettingsStatus: &AgentConnectionSettingsStatus{
				LastConnectionSettingsHash: agent.Status.ConnectionSettingsStatus.LastConnectionSettingsHash,
				Status:                     agent.Status.ConnectionSettingsStatus.Status,
				ErrorMessage:               agent.Status.ConnectionSettingsStatus.ErrorMessage,
			},
			Conditions:         AgentConditionsFromDomain(agent.Status.Conditions),
			Connected:          agent.Status.Connected,
			ConnectionType:     agent.Status.ConnectionType.String(),
			SequenceNum:        agent.Status.SequenceNum,
			LastCommunicatedAt: bson.NewDateTimeFromTime(agent.Status.LastReportedAt),
			LastCommunicatedTo: agent.Status.LastReportedTo,
		},
	}
}

func agentRestartInfoToBsonDateTime(restartInfo *agentmodel.AgentRestartInfo) bson.DateTime {
	if restartInfo == nil {
		return bson.NewDateTimeFromTime(time.Time{})
	}

	return bson.NewDateTimeFromTime(restartInfo.RequiredRestartedAt)
}

// AgentCapabilitiesFromDomain converts domain model to persistence model.
func AgentCapabilitiesFromDomain(ac *agent.Capabilities) *AgentCapabilities {
	if ac == nil {
		return nil
	}

	return (*AgentCapabilities)(ac)
}

// AgentDescriptionFromDomain converts domain model to persistence model.
func AgentDescriptionFromDomain(ads *agent.Description) *AgentDescription {
	if ads == nil {
		return nil
	}

	return &AgentDescription{
		IdentifyingAttributes:    MapToKeyValuePairs(ads.IdentifyingAttributes),
		NonIdentifyingAttributes: MapToKeyValuePairs(ads.NonIdentifyingAttributes),
	}
}

// AgentEffectiveConfigFromDomain converts domain model to persistence model.
func AgentEffectiveConfigFromDomain(aec *agentmodel.AgentEffectiveConfig) *AgentEffectiveConfig {
	if aec == nil {
		return nil
	}

	return &AgentEffectiveConfig{
		ConfigMap: AgentConfigMap{
			ConfigMap: lo.MapValues(aec.ConfigMap.ConfigMap,
				func(configFile agentmodel.AgentConfigFile, _ string) AgentConfigFile {
					return AgentConfigFile{
						Body: bson.Binary{
							Subtype: bson.TypeBinaryGeneric,
							Data:    configFile.Body,
						},
						ContentType: configFile.ContentType,
					}
				}),
		},
	}
}

// AgentPackageStatusesFromDomain converts domain model to persistence model.
func AgentPackageStatusesFromDomain(aps *agentmodel.AgentPackageStatuses) *AgentPackageStatuses {
	if aps == nil {
		return nil
	}

	return &AgentPackageStatuses{
		Packages: lo.MapValues(aps.Packages,
			func(pss agentmodel.AgentPackageStatusEntry, _ string) AgentPackageStatus {
				return AgentPackageStatus{
					Name:            pss.Name,
					AgentHasVersion: pss.AgentHasVersion,
					AgentHasHash: bson.Binary{
						Subtype: bson.TypeBinaryGeneric,
						Data:    pss.AgentHasHash,
					},
					ServerOfferedVersion: pss.ServerOfferedVersion,
					Status:               AgentPackageStatusEnum(pss.Status),
					ErrorMessage:         pss.ErrorMessage,
				}
			}),
		ServerProvidedAllPackgesHash: bson.Binary{
			Subtype: bson.TypeBinaryGeneric,
			Data:    aps.ServerProvidedAllPackgesHash,
		},
		ErrorMessage: aps.ErrorMessage,
	}
}

// AgentComponentHealthFromDomain converts domain model to persistence model.
func AgentComponentHealthFromDomain(ach *agentmodel.AgentComponentHealth) *AgentComponentHealth {
	if ach == nil {
		return nil
	}

	return &AgentComponentHealth{
		Healthy:             ach.Healthy,
		StartTimeUnixMilli:  ach.StartTime.UnixMilli(),
		LastError:           ach.LastError,
		Status:              ach.Status,
		StatusTimeUnixMilli: ach.StatusTime.UnixMilli(),
		ComponentHealthMap: lo.MapValues(ach.ComponentHealthMap,
			func(ach agentmodel.AgentComponentHealth, _ string) AgentComponentHealth {
				return *AgentComponentHealthFromDomain(&ach)
			}),
	}
}

// AgentSpecRemoteConfigFromDomain converts domain model to persistence model.
func AgentSpecRemoteConfigFromDomain(arc *agentmodel.AgentSpecRemoteConfig) *AgentSpecRemoteConfig {
	if arc == nil || len(arc.ConfigMap.ConfigMap) == 0 {
		return nil
	}

	configMap := make(map[string]AgentConfigFile, len(arc.ConfigMap.ConfigMap))
	for name, file := range arc.ConfigMap.ConfigMap {
		configMap[name] = AgentConfigFile{
			Body: bson.Binary{
				Subtype: bson.TypeBinaryGeneric,
				Data:    file.Body,
			},
			ContentType: file.ContentType,
		}
	}

	return &AgentSpecRemoteConfig{
		ConfigMap:          configMap,
		LegacyRemoteConfig: nil,
	}
}

// AgentCustomCapabilitiesFromDomain converts domain model to persistence model.
func AgentCustomCapabilitiesFromDomain(acc *agentmodel.AgentCustomCapabilities) *AgentCustomCapabilities {
	if acc == nil {
		return nil
	}

	return &AgentCustomCapabilities{
		Capabilities: acc.Capabilities,
	}
}

// ComponentDetailsFromDomain converts domain model to persistence model.
func ComponentDetailsFromDomain(cd *agentmodel.ComponentDetails) *ComponentDetails {
	return &ComponentDetails{
		Metadata: cd.Metadata,
		SubComponentMap: lo.MapValues(cd.SubComponentMap,
			func(subComp agentmodel.ComponentDetails, _ string) ComponentDetails {
				return *ComponentDetailsFromDomain(&subComp)
			}),
	}
}

// AgentAvailableComponentsFromDomain converts domain model to persistence model.
func AgentAvailableComponentsFromDomain(acc *agentmodel.AgentAvailableComponents) *AgentAvailableComponents {
	if acc == nil {
		return nil
	}

	return &AgentAvailableComponents{
		Components: lo.MapValues(acc.Components,
			func(cd agentmodel.ComponentDetails, _ string) ComponentDetails {
				return *ComponentDetailsFromDomain(&cd)
			}),
		Hash: bson.Binary{
			Subtype: bson.TypeBinaryGeneric,
			Data:    acc.Hash,
		},
	}
}

// ToDomain converts the AgentRemoteConfigStatus to domain model.
func (arcs *AgentRemoteConfigStatus) ToDomain() agentmodel.AgentRemoteConfigStatus {
	if arcs == nil {
		return agentmodel.AgentRemoteConfigStatus{
			LastRemoteConfigHash: nil,
			LastFailedHash:       nil,
			LastFailedError:      "",
			LastFailedAt:         time.Time{},
			Status:               agentmodel.RemoteConfigStatusUnset,
			ErrorMessage:         "",
			LastUpdatedAt:        time.Time{},
		}
	}

	var lastRemoteConfigHash []byte
	if arcs.LastRemoteConfigHash != nil {
		lastRemoteConfigHash = arcs.LastRemoteConfigHash.Data
	}

	return agentmodel.AgentRemoteConfigStatus{
		LastRemoteConfigHash: lastRemoteConfigHash,
		LastFailedHash:       arcs.LastFailedHash,
		LastFailedError:      arcs.LastFailedError,
		LastFailedAt:         arcs.LastFailedAt,
		Status:               agentmodel.RemoteConfigStatus(arcs.Status),
		ErrorMessage:         arcs.ErrorMessage,
		LastUpdatedAt:        arcs.LastUpdatedAt,
	}
}

// AgentRemoteConfigStatusFromDomain converts domain model to persistence model.
func AgentRemoteConfigStatusFromDomain(arcs *agentmodel.AgentRemoteConfigStatus) *AgentRemoteConfigStatus {
	if arcs == nil {
		return nil
	}

	var lastRemoteConfigHash *bson.Binary
	if arcs.LastRemoteConfigHash != nil {
		lastRemoteConfigHash = &bson.Binary{
			Subtype: bson.TypeBinaryGeneric,
			Data:    arcs.LastRemoteConfigHash,
		}
	}

	return &AgentRemoteConfigStatus{
		LastRemoteConfigHash: lastRemoteConfigHash,
		LastFailedHash:       arcs.LastFailedHash,
		LastFailedError:      arcs.LastFailedError,
		LastFailedAt:         arcs.LastFailedAt,
		LastUpdatedAt:        arcs.LastUpdatedAt,
		Status:               AgentRemoteConfigStatusEnum(arcs.Status),
		ErrorMessage:         arcs.ErrorMessage,
	}
}

// AgentConditionsFromDomain converts domain conditions to persistence model.
func AgentConditionsFromDomain(conditions []agentmodel.AgentCondition) []AgentCondition {
	if len(conditions) == 0 {
		return nil
	}

	result := make([]AgentCondition, len(conditions))
	for i, condition := range conditions {
		result[i] = AgentCondition{
			Type:               string(condition.Type),
			LastTransitionTime: bson.NewDateTimeFromTime(condition.LastTransitionTime),
			Status:             string(condition.Status),
			Reason:             condition.Reason,
			Message:            condition.Message,
		}
	}

	return result
}
