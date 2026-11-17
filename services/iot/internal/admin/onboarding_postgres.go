package admin

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iot-kit/sdk/cloud-sdk/core"
	"github.com/jackc/pgx/v5/pgxpool"
)

type OnboardingDirectory interface {
	ListDevices(context.Context, DeviceQuery) (OnboardingDevicePage, error)
	GetDevice(context.Context, string) (OnboardingDevice, error)
	ListBindings(context.Context, BindingQuery) (DeviceBindingPage, error)
	GetBinding(context.Context, string) (DeviceBinding, error)
}

type PostgresOnboardingDirectory struct {
	pool        *pgxpool.Pool
	presenceTTL time.Duration
	now         func() time.Time
}

func OpenPostgresOnboardingDirectory(ctx context.Context, dsn string, presenceTTL time.Duration) (*PostgresOnboardingDirectory, error) {
	if strings.TrimSpace(dsn) == "" || presenceTTL <= 0 {
		return nil, core.ErrInvalidArgument
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("%w: parse onboarding read database config", core.ErrUnavailable)
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("%w: open onboarding read database", core.ErrUnavailable)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("%w: ping onboarding read database", core.ErrUnavailable)
	}
	return &PostgresOnboardingDirectory{pool: pool, presenceTTL: presenceTTL, now: time.Now}, nil
}

func (d *PostgresOnboardingDirectory) Close() { d.pool.Close() }

func (d *PostgresOnboardingDirectory) ListDevices(ctx context.Context, query DeviceQuery) (OnboardingDevicePage, error) {
	query.ListQuery = normalizeListQuery(query.ListQuery)
	if err := validateDeviceQuery(query); err != nil {
		return OnboardingDevicePage{}, err
	}
	items, err := d.queryDevices(ctx, query, "", false)
	if err != nil {
		return OnboardingDevicePage{}, err
	}
	pageItems, hasMore := trimPage(items, query.Limit)
	return OnboardingDevicePage{
		Items: pageItems, Offset: query.Offset, Limit: query.Limit,
		HasMore: hasMore, NextOffset: nextOffset(query.Offset, len(pageItems), hasMore),
	}, nil
}

func (d *PostgresOnboardingDirectory) GetDevice(ctx context.Context, deviceID string) (OnboardingDevice, error) {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return OnboardingDevice{}, core.ErrInvalidArgument
	}
	items, err := d.queryDevices(ctx, DeviceQuery{ListQuery: ListQuery{Limit: 1}}, deviceID, false)
	if err != nil {
		return OnboardingDevice{}, err
	}
	if len(items) == 0 {
		return OnboardingDevice{}, core.ErrNotFound
	}
	return items[0], nil
}

func (d *PostgresOnboardingDirectory) ListBindings(ctx context.Context, query BindingQuery) (DeviceBindingPage, error) {
	query.ListQuery = normalizeListQuery(query.ListQuery)
	if err := validateBindingQuery(query); err != nil {
		return DeviceBindingPage{}, err
	}
	devices, err := d.queryDevices(ctx, DeviceQuery{
		ListQuery:  query.ListQuery,
		ClaimState: query.ClaimState,
	}, "", true, query.UserID)
	if err != nil {
		return DeviceBindingPage{}, err
	}
	deviceItems, hasMore := trimPage(devices, query.Limit)
	items := make([]DeviceBinding, 0, len(deviceItems))
	for _, device := range deviceItems {
		items = append(items, toBinding(device))
	}
	return DeviceBindingPage{
		Items: items, Offset: query.Offset, Limit: query.Limit,
		HasMore: hasMore, NextOffset: nextOffset(query.Offset, len(items), hasMore),
	}, nil
}

func (d *PostgresOnboardingDirectory) GetBinding(ctx context.Context, deviceID string) (DeviceBinding, error) {
	device, err := d.GetDevice(ctx, deviceID)
	if err != nil {
		return DeviceBinding{}, err
	}
	if device.OwnerUserID == "" {
		return DeviceBinding{}, core.ErrNotFound
	}
	return toBinding(device), nil
}

func (d *PostgresOnboardingDirectory) queryDevices(ctx context.Context, query DeviceQuery, deviceID string, claimedOnly bool, userIDs ...string) ([]OnboardingDevice, error) {
	now := d.now()
	var sql strings.Builder
	sql.WriteString(`SELECT device_id, device_name, provisioning_state,
		COALESCE(owner_user_id,''), claim_state, COALESCE(app_id,''),
		last_seen, created_at, updated_at
		FROM device_identities WHERE true`)
	args := []any{}
	add := func(value any) string {
		args = append(args, value)
		return fmt.Sprintf("$%d", len(args))
	}
	if deviceID != "" {
		sql.WriteString(" AND device_id=")
		sql.WriteString(add(deviceID))
	}
	if claimedOnly {
		sql.WriteString(" AND owner_user_id IS NOT NULL")
	}
	if len(userIDs) > 0 && strings.TrimSpace(userIDs[0]) != "" {
		sql.WriteString(" AND owner_user_id=")
		sql.WriteString(add(strings.TrimSpace(userIDs[0])))
	}
	if query.Query != "" {
		placeholder := add("%" + escapeLike(query.Query) + "%")
		sql.WriteString(" AND (device_id ILIKE ")
		sql.WriteString(placeholder)
		sql.WriteString(` ESCAPE '\' OR device_name ILIKE `)
		sql.WriteString(placeholder)
		sql.WriteString(` ESCAPE '\' OR COALESCE(owner_user_id,'') ILIKE `)
		sql.WriteString(placeholder)
		sql.WriteString(` ESCAPE '\' OR COALESCE(app_id,'') ILIKE `)
		sql.WriteString(placeholder)
		sql.WriteString(` ESCAPE '\')`)
	}
	if query.ProvisioningState != "" {
		sql.WriteString(" AND provisioning_state=")
		sql.WriteString(add(query.ProvisioningState))
	}
	if query.ClaimState != "" {
		sql.WriteString(" AND claim_state=")
		sql.WriteString(add(query.ClaimState))
	}
	if query.Presence != "" {
		cutoff := now.Add(-d.presenceTTL)
		if query.Presence == "online" {
			sql.WriteString(" AND last_seen IS NOT NULL AND last_seen>=")
		} else {
			sql.WriteString(" AND (last_seen IS NULL OR last_seen<")
		}
		sql.WriteString(add(cutoff))
		if query.Presence == "offline" {
			sql.WriteString(")")
		}
	}
	sql.WriteString(" ORDER BY device_id")
	if deviceID == "" {
		sql.WriteString(" LIMIT ")
		sql.WriteString(add(query.Limit + 1))
		sql.WriteString(" OFFSET ")
		sql.WriteString(add(query.Offset))
	}

	rows, err := d.pool.Query(ctx, sql.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("%w: list onboarding devices", core.ErrUnavailable)
	}
	defer rows.Close()
	items := []OnboardingDevice{}
	for rows.Next() {
		var item OnboardingDevice
		if err := rows.Scan(
			&item.DeviceID, &item.DeviceName, &item.ProvisioningState,
			&item.OwnerUserID, &item.ClaimState, &item.AppID,
			&item.LastSeen, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("%w: scan onboarding device", core.ErrUnavailable)
		}
		item.Presence = "offline"
		if item.LastSeen != nil && now.Sub(*item.LastSeen) <= d.presenceTTL {
			item.Presence = "online"
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%w: iterate onboarding devices", core.ErrUnavailable)
	}
	return items, nil
}

func normalizeListQuery(query ListQuery) ListQuery {
	query.Query = strings.TrimSpace(query.Query)
	if query.Limit == 0 {
		query.Limit = DefaultPageSize
	}
	return query
}

func validateListQuery(query ListQuery) error {
	if query.Offset < 0 || query.Limit < 1 || query.Limit > MaxPageSize || utf8.RuneCountInString(query.Query) > 100 {
		return core.ErrInvalidArgument
	}
	return nil
}

func validateDeviceQuery(query DeviceQuery) error {
	if err := validateListQuery(query.ListQuery); err != nil {
		return err
	}
	if !oneOf(query.ProvisioningState, "", "pending", "ready", "failed") ||
		!oneOf(query.ClaimState, "", "unclaimed", "pending", "ready") ||
		!oneOf(query.Presence, "", "online", "offline") {
		return core.ErrInvalidArgument
	}
	return nil
}

func validateBindingQuery(query BindingQuery) error {
	if err := validateListQuery(query.ListQuery); err != nil {
		return err
	}
	if !oneOf(query.ClaimState, "", "pending", "ready") || utf8.RuneCountInString(strings.TrimSpace(query.UserID)) > 128 {
		return core.ErrInvalidArgument
	}
	return nil
}

func oneOf(value string, values ...string) bool {
	for _, candidate := range values {
		if value == candidate {
			return true
		}
	}
	return false
}

func escapeLike(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `%`, `\%`)
	return strings.ReplaceAll(value, `_`, `\_`)
}

func trimPage[T any](items []T, limit int) ([]T, bool) {
	if len(items) <= limit {
		return items, false
	}
	return items[:limit], true
}

func nextOffset(offset, count int, hasMore bool) int {
	if !hasMore {
		return 0
	}
	return offset + count
}

func toBinding(device OnboardingDevice) DeviceBinding {
	return DeviceBinding{
		UserID: device.OwnerUserID, DeviceID: device.DeviceID, DeviceName: device.DeviceName,
		AppID: device.AppID, ProvisioningState: device.ProvisioningState,
		ClaimState: device.ClaimState, Presence: device.Presence, LastSeen: device.LastSeen,
	}
}

var _ OnboardingDirectory = (*PostgresOnboardingDirectory)(nil)
