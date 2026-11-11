-- Effective capabilities for the `can(x)` contract.
--
-- Personal accounts: their own unexpired grants.
-- Sub-accounts: their own unexpired grants UNION unexpired parent grants;
-- an unexpired own grant shadows the parent grant for the same slug, while an
-- expired own grant does NOT shadow (the parent grant keeps working).

-- name: ListEffectiveCapabilities :many
WITH own AS (
  SELECT g.capability_slug, g.source, g.expires_at
  FROM capability_grants g
  WHERE g.account_id = sqlc.arg('account_id')::text::uuid
    AND (g.expires_at IS NULL OR g.expires_at > now())
),
inherited AS (
  SELECT g.capability_slug, g.source, g.expires_at
  FROM capability_grants g
  WHERE sqlc.narg('parent_account_id')::text IS NOT NULL
    AND g.account_id = sqlc.narg('parent_account_id')::text::uuid
    AND (g.expires_at IS NULL OR g.expires_at > now())
    AND NOT EXISTS (
      SELECT 1 FROM own o WHERE o.capability_slug = g.capability_slug
    )
),
merged AS (
  SELECT capability_slug, source, expires_at, false AS inherited FROM own
  UNION ALL
  SELECT capability_slug, source, expires_at, true AS inherited FROM inherited
)
SELECT
  m.capability_slug AS slug,
  d.name,
  d.description,
  d.group_key,
  m.source,
  m.expires_at,
  m.inherited
FROM merged m
JOIN capability_definitions d ON d.slug = m.capability_slug
ORDER BY d.group_key, m.capability_slug;
