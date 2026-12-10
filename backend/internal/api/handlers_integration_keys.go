package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"backend/internal/generated/api/generated"
	"backend/internal/generated/ent"
	"backend/internal/plugin"
	"backend/internal/repository"
	"backend/internal/response"
	"backend/internal/service"
)

func (h *Handlers) ListIntegrationKeys(w http.ResponseWriter, r *http.Request, tenantId string) {
	if !h.requirePlatformContext(w, r) {
		return
	}
	rows, err := h.integrationKeys.List(r.Context(), tenantId)
	if err != nil {
		writeEntError(w, err)
		return
	}
	items := make([]generated.IntegrationKey, 0, len(rows))
	for _, k := range rows {
		items = append(items, toAPIIntegrationKey(k))
	}
	response.WriteJSON(w, http.StatusOK, generated.IntegrationKeyList{Items: items})
}

func (h *Handlers) CreateIntegrationKey(w http.ResponseWriter, r *http.Request, tenantId string) {
	if !h.requirePlatformContext(w, r) {
		return
	}
	var body generated.IntegrationKeyCreate
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "Invalid request body")
		return
	}
	key, row, err := h.integrationKeys.Create(r.Context(), tenantId, body.Name, string(body.Scope), body.Plugin)
	if errors.Is(err, service.ErrIntegrationKeyRequest) {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if err != nil {
		writeEntError(w, err)
		return
	}
	response.WriteJSON(w, http.StatusCreated, generated.IntegrationKeyCreated{Key: key, IntegrationKey: toAPIIntegrationKey(row)})
}

func (h *Handlers) RevokeIntegrationKey(w http.ResponseWriter, r *http.Request, tenantId string, keyId string) {
	if !h.requirePlatformContext(w, r) {
		return
	}
	row, err := h.integrationKeys.Revoke(r.Context(), tenantId, keyId)
	if errors.Is(err, service.ErrIntegrationKeyNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such key")
		return
	}
	if err != nil {
		writeEntError(w, err)
		return
	}
	response.WriteJSON(w, http.StatusOK, toAPIIntegrationKey(row))
}

// TestTenantPluginConnection runs the plugin's test call as the tenant, in a
// tenant tx of its own, so the plugin reads that tenant's settings.
func (h *Handlers) TestTenantPluginConnection(w http.ResponseWriter, r *http.Request, tenantId string, key string) {
	if !h.requirePlatformContext(w, r) {
		return
	}
	tester, err := h.plugins.ConnectionTester(key)
	if errors.Is(err, plugin.ErrUnknownPlugin) || errors.Is(err, plugin.ErrNoConnection) {
		writeError(w, http.StatusNotFound, "not_found", "This plugin has no connection to test")
		return
	}
	if err != nil {
		writeEntError(w, err)
		return
	}
	var result plugin.ConnectionTestResult
	if err := repository.RunInTenantTx(r.Context(), h.appDB.DB, tenantId, func(ctx context.Context) error {
		result = tester.TestConnection(ctx)
		return nil
	}); err != nil {
		writeEntError(w, err)
		return
	}
	response.WriteJSON(w, http.StatusOK, generated.PluginConnectionTest{
		Result:  generated.PluginConnectionTestResult(result.Result),
		Message: result.Message,
	})
}

func toAPIIntegrationKey(k *ent.IntegrationKey) generated.IntegrationKey {
	return generated.IntegrationKey{
		Id:         k.ID,
		Name:       k.Name,
		Prefix:     k.Prefix,
		Scope:      generated.IntegrationKeyScope(k.Scope),
		Plugin:     k.Plugin,
		CreatedAt:  k.CreatedAt,
		LastUsedAt: k.LastUsedAt,
		RevokedAt:  k.RevokedAt,
	}
}
