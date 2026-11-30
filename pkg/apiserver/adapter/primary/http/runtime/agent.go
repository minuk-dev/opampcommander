package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	v1 "github.com/minuk-dev/opampcommander/api/v1"
	"github.com/minuk-dev/opampcommander/pkg/apiserver/application/port"
	"github.com/minuk-dev/opampcommander/pkg/apiserver/ginutil"
)

const (
	runtimeAgentPath = "/api/runtime/v1/namespaces/:namespace/agents"
	maxFleetPageSize = 100
	maxAgentResponse = 4 << 20
	maxFleetCursor   = 4096
)

var agentPrefix = regexp.MustCompile(`^[a-zA-Z0-9-]{0,64}$`)

type fleetCursor struct {
	Scope     port.AgentRuntimeScope `json:"scope"`
	Prefix    string                 `json:"prefix"`
	Connected bool                   `json:"connected"`
	After     string                 `json:"after"`
}

func (c *Controller) agentScope(requestContext context.Context, ctx *gin.Context) (port.AgentRuntimeScope, bool) {
	values := ctx.Request.URL.Query()
	installation := values["installationUID"]
	namespaces := values["namespaceUID"]

	if len(installation) != 1 || len(namespaces) != 1 || installation[0] == "" || namespaces[0] == "" {
		ginutil.ProblemResponse(ctx, http.StatusBadRequest, "Both runtime scope UIDs are required")

		return port.AgentRuntimeScope{}, false
	}

	namespace := c.requestNamespace(requestContext, ctx)
	if namespace == nil {
		return port.AgentRuntimeScope{}, false
	}

	scope := port.AgentRuntimeScope{
		Namespace: namespace.Name, NamespaceUID: string(namespace.UID), InstallationUID: c.config.InstallationUID,
	}
	if installation[0] != scope.InstallationUID || namespaces[0] != scope.NamespaceUID {
		ginutil.ProblemResponse(ctx, http.StatusForbidden, "Runtime scope does not match the current namespace")

		return port.AgentRuntimeScope{}, false
	}

	return scope, true
}

func (c *Controller) listAgents(ctx *gin.Context) {
	ctx.Header("Cache-Control", "no-store")

	requestContext, cancel := context.WithTimeout(ctx.Request.Context(), lookupTimeout)
	defer cancel()

	scope, scopeValid := c.agentScope(requestContext, ctx)
	if !scopeValid {
		return
	}

	query, ok := fleetQuery(ctx, scope)
	if !ok {
		return
	}

	items, err := c.fleet.List(requestContext, scope, query)
	if err != nil || len(items) > query.Limit || !allScoped(items, scope) {
		ginutil.ProblemResponse(ctx, http.StatusServiceUnavailable, "Runtime Agent inventory unavailable")

		return
	}

	next := ""

	if len(items) == query.Limit {
		items = items[:len(items)-1]
		cursor := fleetCursor{
			Scope: scope, Prefix: query.Prefix, Connected: query.ConnectedOnly,
			After: items[len(items)-1].Metadata.InstanceUID.String(),
		}

		raw, err := json.Marshal(cursor)
		if err != nil {
			ginutil.ProblemResponse(ctx, http.StatusServiceUnavailable, "Runtime Agent continuation unavailable")

			return
		}

		next = base64.RawURLEncoding.EncodeToString(raw)
	}

	if !c.scopeStillCurrent(requestContext, ctx, scope) {
		return
	}

	body := v1.ListResponse[v1.RuntimeAgent]{
		Kind: "RuntimeAgentList", APIVersion: "runtime.opampcommander.io/v1",
		//exhaustruct:ignore
		Metadata: v1.ListMeta{Continue: next},
		Items:    items,
	}
	ctx.JSON(http.StatusOK, body)
}

func (c *Controller) getAgent(ctx *gin.Context) {
	ctx.Header("Cache-Control", "no-store")

	requestContext, cancel := context.WithTimeout(ctx.Request.Context(), lookupTimeout)
	defer cancel()

	uid, err := uuid.Parse(ctx.Param("instanceUID"))
	if err != nil || uid == uuid.Nil || uid.String() != ctx.Param("instanceUID") {
		ginutil.ProblemResponse(ctx, http.StatusBadRequest, "Agent instance UID must be a canonical nonzero UUID")

		return
	}

	scope, ok := c.agentScope(requestContext, ctx)
	if !ok {
		return
	}

	item, err := c.fleet.Get(requestContext, scope, uid)
	if errors.Is(err, port.ErrAgentEnrollmentNotFound) {
		ginutil.ProblemResponse(ctx, http.StatusNotFound, "Runtime Agent not found")

		return
	}

	if err != nil || !allScoped([]v1.RuntimeAgent{item}, scope) || item.Metadata.InstanceUID != uid {
		ginutil.ProblemResponse(ctx, http.StatusServiceUnavailable, "Runtime Agent inventory unavailable")

		return
	}

	body, err := json.Marshal(item)
	if err != nil || len(body) > maxAgentResponse {
		ginutil.ProblemResponse(ctx, http.StatusServiceUnavailable, "Runtime Agent projection exceeds the response limit")

		return
	}

	if c.scopeStillCurrent(requestContext, ctx, scope) {
		ctx.Data(http.StatusOK, "application/json", body)
	}
}

func (c *Controller) scopeStillCurrent(
	ctx context.Context, ginContext *gin.Context, scope port.AgentRuntimeScope,
) bool {
	namespace := c.requestNamespace(ctx, ginContext)
	if namespace == nil {
		return false
	}

	if string(namespace.UID) != scope.NamespaceUID {
		ginutil.ProblemResponse(ginContext, http.StatusForbidden, "Runtime namespace changed during the request")

		return false
	}

	return true
}

func allScoped(items []v1.RuntimeAgent, scope port.AgentRuntimeScope) bool {
	for _, item := range items {
		if item.Metadata.InstanceUID == uuid.Nil || item.Metadata.Namespace != scope.Namespace ||
			item.Metadata.InstallationUID != scope.InstallationUID || item.Metadata.NamespaceUID != scope.NamespaceUID {
			return false
		}
	}

	return items != nil
}

func fleetQuery(ctx *gin.Context, scope port.AgentRuntimeScope) (port.AgentRuntimeQuery, bool) {
	limit, err := strconv.Atoi(ctx.DefaultQuery("limit", "100"))
	if err != nil || limit < 1 || limit > maxFleetPageSize {
		ginutil.ProblemResponse(ctx, http.StatusBadRequest, "Fleet limit must be between 1 and 100")

		return port.AgentRuntimeQuery{}, false
	}

	connected, err := strconv.ParseBool(ctx.DefaultQuery("connected", "false"))
	prefix := ctx.Query("q")

	if err != nil || !agentPrefix.MatchString(prefix) {
		ginutil.ProblemResponse(ctx, http.StatusBadRequest, "Invalid Fleet search or connected filter")

		return port.AgentRuntimeQuery{}, false
	}

	query := port.AgentRuntimeQuery{Limit: limit + 1, Prefix: strings.ToLower(prefix), ConnectedOnly: connected, After: ""}
	if token := ctx.Query("continue"); token != "" {
		after, ok := decodeFleetCursor(token, scope, query)
		if !ok {
			ginutil.ProblemResponse(ctx, http.StatusBadRequest, "Invalid Fleet continuation token")

			return port.AgentRuntimeQuery{}, false
		}

		query.After = after
	}

	return query, true
}

func decodeFleetCursor(token string, scope port.AgentRuntimeScope, query port.AgentRuntimeQuery) (string, bool) {
	if len(token) > maxFleetCursor {
		return "", false
	}

	var cursor fleetCursor

	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || json.Unmarshal(raw, &cursor) != nil || cursor.Scope != scope ||
		cursor.Prefix != query.Prefix || cursor.Connected != query.ConnectedOnly {
		return "", false
	}

	uid, err := uuid.Parse(cursor.After)
	if err != nil || uid == uuid.Nil || uid.String() != cursor.After || !strings.HasPrefix(cursor.After, query.Prefix) {
		return "", false
	}

	return uid.String(), true
}
