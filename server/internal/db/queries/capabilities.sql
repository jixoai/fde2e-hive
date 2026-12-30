-- Effective capabilities for the `can(x)` contract.
--
-- Effective set = own unexpired direct grants UNION unexpired grants of every
-- active organization the account belongs to (active member, active org).
-- An unexpired own grant shadows the organization grant for the same slug; an
-- expired own grant does NOT shadow (the organization grant keeps working).
-- Multiple organizations are unioned.

-- name: ListEffectiveCapabilities :many
WITH own AS (
  SELECT g.capability_slug, g.source, g.expires_at
  FROM capability_grants g
  WHERE g.account_id = sqlc.arg('account_id')::text::uuid
    AND (g.expires_at IS NULL OR g.expires_at > now())
),
org_grants AS (
  SELECT og.capability_slug, og.source, og.expires_at
  FROM org_capability_grants og
  JOIN orgs o ON o.id = og.org_id AND o.status = 'active'
  JOIN org_members om ON om.org_id = o.id
    AND om.account_id = sqlc.arg('account_id')::text::uuid
    AND om.status = 'active'
    AND (om.expires_at IS NULL OR om.expires_at > now())
  WHERE (og.expires_at IS NULL OR og.expires_at > now())
),
inherited AS (
  SELECT capability_slug, source, expires_at
  FROM org_grants g
  WHERE NOT EXISTS (
    SELECT 1 FROM own o WHERE o.capability_slug = g.capability_slug
  )
),
merged AS (
  SELECT capability_slug, source, expires_at, false AS inherited FROM own
  UNION ALL
  SELECT capability_slug, source, expires_at, true AS inherited FROM inherited
)
SELECT DISTINCT ON (m.capability_slug)
  m.capability_slug AS slug,
  d.name,
  d.description,
  d.group_key,
  d.realm_scope,
  m.source,
  m.expires_at,
  m.inherited
FROM merged m
JOIN capability_definitions d ON d.slug = m.capability_slug
ORDER BY m.capability_slug, m.inherited ASC, d.group_key;

-- name: ListEffectiveDomainScopeRows :many
-- Effective domains:* grant rows (own + inherited, same shadowing rules as
-- ListEffectiveCapabilities) with their stored domain scopes. One row per
-- (grant, scope); a grant with no scope rows yields domain_scope NULL (legacy
-- unrestricted grant). Go callers merge per capability: any NULL row among the
-- effective grants for a slug -> unrestricted; otherwise union the non-null
-- scopes.
WITH own AS (
  SELECT g.id AS grant_id, g.capability_slug AS slug
  FROM capability_grants g
  WHERE g.account_id = sqlc.arg('account_id')::text::uuid
    AND (g.expires_at IS NULL OR g.expires_at > now())
    AND g.capability_slug LIKE 'domains:%'
),
org_grants AS (
  SELECT og.id AS grant_id, og.capability_slug AS slug
  FROM org_capability_grants og
  JOIN orgs o ON o.id = og.org_id AND o.status = 'active'
  JOIN org_members om ON om.org_id = o.id
    AND om.account_id = sqlc.arg('account_id')::text::uuid
    AND om.status = 'active'
    AND (om.expires_at IS NULL OR om.expires_at > now())
  WHERE (og.expires_at IS NULL OR og.expires_at > now())
    AND og.capability_slug LIKE 'domains:%'
),
inherited AS (
  SELECT grant_id, slug FROM org_grants g
  WHERE NOT EXISTS (SELECT 1 FROM own o WHERE o.slug = g.slug)
)
SELECT owned.slug, false AS inherited, s.domain_scope
FROM own owned
LEFT JOIN capability_grant_domain_scopes s ON s.grant_id = owned.grant_id
UNION ALL
SELECT inh.slug, true AS inherited, os.domain_scope
FROM inherited inh
LEFT JOIN org_capability_grant_domain_scopes os ON os.grant_id = inh.grant_id
ORDER BY 1, 2, 3;

-- name: ListDirectDomainScopeRows :many
-- Direct (account) grant scope rows for the admin capability editor: only
-- grants that actually carry scope rows appear here; an absent slug means the
-- direct grant is unrestricted (legacy).
SELECT
  g.capability_slug AS slug,
  s.domain_scope
FROM capability_grants g
JOIN capability_grant_domain_scopes s ON s.grant_id = g.id
WHERE g.account_id = sqlc.arg('account_id')::text::uuid
ORDER BY g.capability_slug, s.domain_scope;
