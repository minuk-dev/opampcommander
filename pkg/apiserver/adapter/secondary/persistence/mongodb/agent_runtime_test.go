package mongodb_test

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/minuk-dev/opampcommander/pkg/apiserver/adapter/secondary/persistence/mongodb"
	"github.com/minuk-dev/opampcommander/pkg/apiserver/application/port"
	readservice "github.com/minuk-dev/opampcommander/pkg/apiserver/application/service/agent"
	agentmodel "github.com/minuk-dev/opampcommander/pkg/apiserver/domain/agent"
	agentdescription "github.com/minuk-dev/opampcommander/pkg/apiserver/domain/agent/agent"
	"github.com/minuk-dev/opampcommander/pkg/apiserver/domain/model"
)

func TestRuntimeAgentIndexAcrossServerStarts(t *testing.T) {
	t.Parallel()
	testcontainers.SkipIfProviderIsNotHealthy(t)

	client := startReplicaSetMongo(t)
	keys := bson.D{
		{Key: "metadata.installationUID", Value: 1},
		{Key: "metadata.namespaceUID", Value: 1},
		{Key: "metadata.namespace", Value: 1},
		{Key: "metadata.instanceUidString", Value: 1},
	}
	installation := bson.E{Key: "metadata.installationUID", Value: bson.D{{Key: "$exists", Value: true}}}
	namespace := bson.E{Key: "metadata.namespaceUID", Value: bson.D{{Key: "$exists", Value: true}}}

	for _, tc := range []struct {
		name       string
		existing   bson.D
		compatible bool
	}{
		{name: "new database", existing: nil, compatible: true},
		{name: "ordered index", existing: bson.D{installation, namespace}, compatible: true},
		{name: "previous field order", existing: bson.D{namespace, installation}, compatible: true},
		{name: "different predicate", existing: bson.D{installation}, compatible: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctx := t.Context()
			db := client.Database("runtime_index_" + strings.ReplaceAll(tc.name, " ", "_"))

			if tc.existing != nil {
				_, err := db.Collection("agents").Indexes().CreateOne(ctx, mongo.IndexModel{
					Keys: keys, Options: options.Index().SetPartialFilterExpression(tc.existing),
				})
				require.NoError(t, err)
			}

			if !tc.compatible {
				require.ErrorContains(t, mongodb.EnsureSchema(ctx, db, false), "IndexOptionsConflict")

				return
			}

			for range 3 {
				require.NoError(t, mongodb.EnsureSchema(ctx, db, false))
			}
		})
	}
}

func TestRuntimeAgentStorageScope(t *testing.T) {
	t.Parallel()
	testcontainers.SkipIfProviderIsNotHealthy(t)

	ctx := t.Context()
	database := startReplicaSetMongo(t).Database("runtime_agents")
	require.NoError(t, mongodb.EnsureSchema(ctx, database, false))
	repo := mongodb.NewAgentRepository(database, slog.Default())
	reader := readservice.NewRuntimeReader(repo)
	scope := port.AgentRuntimeScope{InstallationUID: "anchor", NamespaceUID: "current", Namespace: "collectors"}
	now := time.Now()
	newAgent := func(id, installation, namespaceUID string, reportedAt time.Time) *agentmodel.Agent {
		item := agentmodel.NewAgent(uuid.MustParse(id), agentmodel.WithNamespace(scope.Namespace))
		item.Metadata.InstallationUID = installation
		item.Metadata.NamespaceUID = namespaceUID
		item.Metadata.Description.IdentifyingAttributes = map[string]string{"service.name": "otelcol", "role": "gateway"}
		item.Metadata.Capabilities = agentdescription.Capabilities(agentdescription.AgentCapabilityReportsHealth)
		item.Status.Connected = true
		item.Status.LastReportedAt = reportedAt
		require.NoError(t, repo.PutAgent(ctx, item))

		return item
	}
	current := newAgent("aaaa0000-0000-4000-8000-000000000001", scope.InstallationUID, scope.NamespaceUID, now)
	stale := newAgent("aaaa0000-0000-4000-8000-000000000002", scope.InstallationUID, scope.NamespaceUID,
		now.Add(-2*agentmodel.DefaultConnectionStaleness))
	legacy := newAgent("aaaa0000-0000-4000-8000-000000000003", "", "", now)
	previous := newAgent("aaaa0000-0000-4000-8000-000000000004", scope.InstallationUID, "previous", now)
	other := newAgent("aaaa0000-0000-4000-8000-000000000005", "different-installation", scope.NamespaceUID, now)
	outsidePrefix := newAgent("aaab0000-0000-4000-8000-000000000001", scope.InstallationUID, scope.NamespaceUID, now)
	current.Status.HealthReported = true
	current.Metadata.Capabilities |= agentdescription.Capabilities(agentdescription.AgentCapabilityAcceptsRemoteConfig)
	current.Spec.RemoteConfig = &agentmodel.AgentSpecRemoteConfig{ConfigMap: agentmodel.AgentConfigMap{
		ConfigMap: map[string]agentmodel.AgentConfigFile{
			"collector.yaml": {Body: []byte("service: {}"), ContentType: "text/yaml"},
		},
	}}
	offer, err := current.RemoteConfigOffer()
	require.NoError(t, err)

	current.Status.RemoteConfigStatus.LastRemoteConfigHash = offer.GetConfigHash()
	current.Status.RemoteConfigStatus.Status = agentmodel.RemoteConfigStatusApplied
	require.NoError(t, repo.PutAgent(ctx, current))

	query := port.AgentRuntimeQuery{Limit: 1, Prefix: "aaaa", After: "", ConnectedOnly: false}
	page, err := reader.List(ctx, scope, query)
	require.NoError(t, err)
	require.Len(t, page, 1)
	require.Equal(t, current.Metadata.InstanceUID, page[0].Metadata.InstanceUID)
	require.Equal(t, map[string]string{"service.name": "otelcol"}, page[0].Metadata.Description.IdentifyingAttributes)
	require.Equal(t, new(false), page[0].Status.ComponentHealth.Healthy)
	require.Equal(t, offer.GetConfigHash(), page[0].Status.RemoteConfig.DesiredHash)
	require.Equal(t, "Applied", page[0].Status.RemoteConfig.SyncStatus)

	query.After = current.Metadata.InstanceUID.String()
	page, err = reader.List(ctx, scope, query)
	require.NoError(t, err)
	require.Len(t, page, 1)
	require.Equal(t, stale.Metadata.InstanceUID, page[0].Metadata.InstanceUID)
	require.False(t, page[0].Status.Connected)
	require.Nil(t, page[0].Status.ComponentHealth.Healthy)

	query.ConnectedOnly = true
	page, err = reader.List(ctx, scope, query)
	require.NoError(t, err)
	require.Empty(t, page)

	query.Prefix = ""
	page, err = reader.List(ctx, scope, query)
	require.NoError(t, err)
	require.Len(t, page, 1)
	require.Equal(t, outsidePrefix.Metadata.InstanceUID, page[0].Metadata.InstanceUID)

	for _, foreign := range []*agentmodel.Agent{legacy, previous, other} {
		_, err = reader.Get(ctx, scope, foreign.Metadata.InstanceUID)
		require.ErrorIs(t, err, port.ErrAgentEnrollmentNotFound)
	}

	liveness := agentmodel.NewAgentLivenessFromAgent(current)
	liveness.Connected = false
	liveness.NamespaceUID = "previous"
	require.ErrorIs(t, repo.UpdateAgentLiveness(ctx, liveness), model.ErrResourceNotExist)
	item, err := reader.Get(ctx, scope, current.Metadata.InstanceUID)
	require.NoError(t, err)
	require.True(t, item.Status.Connected)
	require.Equal(t, "gateway", item.Metadata.Description.IdentifyingAttributes["role"])
}
