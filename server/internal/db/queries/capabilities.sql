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
