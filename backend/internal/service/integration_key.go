package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"backend/internal/generated/ent"
	"backend/internal/generated/ent/integrationkey"
	"backend/internal/plugin"
	"backend/internal/repository"
)

const (
	IntegrationScopeCouponsCreate = "coupons:create"
	integrationKeyPrefix          = "cmda_"
	integrationKeySecretLength    = 43
	integrationKeyShownPrefix     = 12
	base62Alphabet                = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

var (
	ErrIntegrationKeyInvalid  = errors.New("integration key: invalid")
	ErrIntegrationKeyNotFound = errors.New("integration key: not found")
	ErrIntegrationKeyRequest  = errors.New("integration key: invalid request")
)

// IntegrationKeyService mints, checks and revokes the keys outside systems use
// to call Comanda. Platform admins manage them per tenant.
type IntegrationKeyService interface {
	// Create returns the full key once; only its hash is stored.
	Create(ctx context.Context, tenantID, name, scope string, pluginKey *string) (string, *ent.IntegrationKey, error)
	List(ctx context.Context, tenantID string) ([]*ent.IntegrationKey, error)
	Revoke(ctx context.Context, tenantID, id string) (*ent.IntegrationKey, error)
	// Check returns the live key of the current tenant behind a presented
	// bearer token that has the scope, and marks it used.
	Check(ctx context.Context, presented, scope string) (*ent.IntegrationKey, error)
}

type integrationKeyService struct {
	client  *ent.Client
	plugins plugin.Service
}

func NewIntegrationKeyService(client *ent.Client, plugins plugin.Service) IntegrationKeyService {
	return &integrationKeyService{client: client, plugins: plugins}
}

func (s *integrationKeyService) ec(ctx context.Context) *ent.Client {
	return repository.ClientFromContext(ctx, s.client)
}

func (s *integrationKeyService) Create(ctx context.Context, tenantID, name, scope string, pluginKey *string) (string, *ent.IntegrationKey, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 60 {
		return "", nil, fmt.Errorf("%w: name must be 1–60 characters", ErrIntegrationKeyRequest)
	}
	if scope != IntegrationScopeCouponsCreate {
		return "", nil, fmt.Errorf("%w: unknown scope %q", ErrIntegrationKeyRequest, scope)
	}
	if pluginKey != nil && !s.plugins.Has(*pluginKey) {
		return "", nil, fmt.Errorf("%w: unknown plugin %q", ErrIntegrationKeyRequest, *pluginKey)
	}
	secret, err := randomString(base62Alphabet, integrationKeySecretLength)
	if err != nil {
		return "", nil, err
	}
	key := integrationKeyPrefix + secret
	row, err := s.ec(ctx).IntegrationKey.Create().
		SetTenantID(tenantID).
		SetName(name).
		SetPrefix(key[:integrationKeyShownPrefix]).
		SetKeyHash(hashIntegrationKey(key)).
		SetScope(scope).
		SetNillablePlugin(pluginKey).
		Save(ctx)
	if err != nil {
		return "", nil, repository.TranslateError(err)
	}
	return key, row, nil
}

func (s *integrationKeyService) List(ctx context.Context, tenantID string) ([]*ent.IntegrationKey, error) {
	rows, err := s.ec(ctx).IntegrationKey.Query().
		Where(integrationkey.TenantIDEQ(tenantID)).
		Order(ent.Desc(integrationkey.FieldCreatedAt)).
		All(ctx)
	return rows, repository.TranslateError(err)
}

func (s *integrationKeyService) Revoke(ctx context.Context, tenantID, id string) (*ent.IntegrationKey, error) {
	row, err := s.ec(ctx).IntegrationKey.Query().
		Where(integrationkey.IDEQ(id), integrationkey.TenantIDEQ(tenantID)).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrIntegrationKeyNotFound
	}
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	if row.RevokedAt != nil {
		return row, nil
	}
	row, err = row.Update().SetRevokedAt(time.Now()).Save(ctx)
	return row, repository.TranslateError(err)
}

func (s *integrationKeyService) Check(ctx context.Context, presented, scope string) (*ent.IntegrationKey, error) {
	if !strings.HasPrefix(presented, integrationKeyPrefix) || len(presented) > 100 {
		return nil, ErrIntegrationKeyInvalid
	}
	row, err := s.ec(ctx).IntegrationKey.Query().
		Where(integrationkey.KeyHashEQ(hashIntegrationKey(presented)), integrationkey.RevokedAtIsNil()).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrIntegrationKeyInvalid
	}
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	if row.Scope != scope {
		return nil, ErrIntegrationKeyInvalid
	}
	if err := row.Update().SetLastUsedAt(time.Now()).Exec(ctx); err != nil {
		return nil, repository.TranslateError(err)
	}
	return row, nil
}

func hashIntegrationKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}
