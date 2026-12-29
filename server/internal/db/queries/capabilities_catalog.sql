-- Capability catalog (definitions + groups). The *effective* set per account
-- (own + inherited, expired filtering) is `ListEffectiveCapabilities` in
-- capabilities.sql; the direct/admin view is `ListDirectCapabilityGrants` in
-- accounts_admin.sql. This file only owns the dictionary itself.

-- name: ListCapabilityGroups :many
SELECT key, name, sort_order
FROM capability_groups
ORDER BY sort_order, key;

-- name: ListCapabilityDefinitions :many
SELECT
  d.slug,
  d.name,
  d.description,
  d.group_key,
  g.name AS group_name,
  g.sort_order AS group_sort_order,
  d.risk,
  d.sort_order,
  d.realm_scope,
  d.created_at,
  d.updated_at
FROM capability_definitions d
JOIN capability_groups g ON g.key = d.group_key
ORDER BY g.sort_order, d.sort_order, d.slug;

-- name: ListCapabilityDefinitionsByGroup :many
SELECT
  d.slug,
  d.name,
  d.description,
  d.group_key,
  g.name AS group_name,
  g.sort_order AS group_sort_order,
  d.risk,
  d.sort_order,
  d.realm_scope,
  d.created_at,
  d.updated_at
FROM capability_definitions d
JOIN capability_groups g ON g.key = d.group_key
WHERE d.group_key = sqlc.arg('group_key')::text
ORDER BY d.sort_order, d.slug;

-- name: GetCapabilityDefinition :one
SELECT
  d.slug,
  d.name,
  d.description,
  d.group_key,
  g.name AS group_name,
  d.risk,
  d.sort_order,
  d.realm_scope,
  d.created_at,
  d.updated_at
FROM capability_definitions d
JOIN capability_groups g ON g.key = d.group_key
WHERE d.slug = sqlc.arg('slug')::text;
