package oidcverifier

import "errors"

// ErrIdentityStateUnavailable distinguishes unavailable durable application identity state from an invalid signature or a denied user.
// ErrIdentityStateUnavailable отличает недоступное durable application identity state от неверной подписи и denied user.
var ErrIdentityStateUnavailable = errors.New("OIDC identity state is unavailable")

// AccessPendingReason is the fixed owner reason for a verified account awaiting its first assignment.
// AccessPendingReason — закрытый код владельца для подтверждённой учётной записи в ожидании первого назначения.
const AccessPendingReason = "OIDC_ACCESS_PENDING"

// ErrAccessPending carries only the typed account state from a verified standard OIDC exchange.
// ErrAccessPending передаёт лишь типизированное состояние учётной записи после проверенного обмена OIDC.
var ErrAccessPending = errors.New("OIDC account awaits access assignment")
