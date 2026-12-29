-- Account domains queries (change hive-account-domains slice 2):
-- SSO one-time codes, organizations/members/invitations/org grants, app catalog
-- state lists/authorizations, permission templates, customer views and lead
-- conversion. IDs cross the HTTP boundary as text; UUID casts live here.

-- ── SSO one-time code ───────────────────────────────────────────────────────

-- name: InsertSSOCode :one
INSERT INTO sso_codes (code_hash, account_id, redirect_to, target, expires_at)
VALUES (sqlc.arg('code_hash')::text, sqlc.arg('account_id')::text::uuid,
        sqlc.arg('redirect_to')::text, sqlc.arg('target')::text, sqlc.arg('expires_at')::timestamptz)
RETURNING id::text AS id, expires_at;

-- name: ConsumeSSOCode :one
UPDATE sso_codes
SET consumed_at = now()
WHERE code_hash = sqlc.arg('code_hash')::text
  AND consumed_at IS NULL
  AND expires_at > now()
RETURNING id::text AS id, account_id::text AS account_id, redirect_to, target;

-- name: DeleteExpiredSSOCodes :execrows
DELETE FROM sso_codes WHERE expires_at < now() - interval '10 minutes';

-- ── organizations ───────────────────────────────────────────────────────────

-- name: ListMyOrgs :many
SELECT
  o.id::text AS id,
  o.name,
  o.slug,
  o.status,
  o.seat_limit,
  o.owner_account_id::text AS owner_account_id,
  om.role AS member_role,
  om.status AS member_status,
  (SELECT count(*)::int FROM org_members m
    WHERE m.org_id = o.id AND m.status = 'active'
      AND (m.expires_at IS NULL OR m.expires_at > now())) AS seats_used,
  (SELECT count(*)::int FROM org_members m WHERE m.org_id = o.id) AS member_count,
  (SELECT count(*)::int FROM app_authorizations aa
    WHERE aa.org_id = o.id AND aa.status = 'active') AS app_count,
  o.created_at
FROM orgs o
JOIN org_members om ON om.org_id = o.id AND om.account_id = sqlc.arg('account_id')::text::uuid
  AND om.status = 'active' AND (om.expires_at IS NULL OR om.expires_at > now())
WHERE o.status <> 'dissolved'
ORDER BY o.created_at DESC, o.id DESC;

-- name: ListOrgsAdmin :many
SELECT
  o.id::text AS id,
  o.name,
  o.slug,
  o.status,
  o.seat_limit,
  o.owner_account_id::text AS owner_account_id,
  COALESCE(owner.username, '')::text AS owner_username,
  COALESCE(owner.display_name, '')::text AS owner_display_name,
  (SELECT count(*)::int FROM org_members m
    WHERE m.org_id = o.id AND m.status = 'active'
      AND (m.expires_at IS NULL OR m.expires_at > now())) AS seats_used,
  (SELECT count(*)::int FROM org_members m WHERE m.org_id = o.id) AS member_count,
  (SELECT count(*)::int FROM app_authorizations aa
    WHERE aa.org_id = o.id AND aa.status = 'active') AS app_count,
  o.created_at
FROM orgs o
LEFT JOIN accounts owner ON owner.id = o.owner_account_id
WHERE (sqlc.narg('search')::text IS NULL
       OR o.name ILIKE '%' || sqlc.narg('search')::text || '%'
       OR o.slug ILIKE '%' || sqlc.narg('search')::text || '%'
       OR owner.username ILIKE '%' || sqlc.narg('search')::text || '%')
  AND (sqlc.narg('status')::text IS NULL OR o.status = sqlc.narg('status')::text)
ORDER BY o.created_at DESC, o.id DESC
LIMIT sqlc.arg('page_size')::int
OFFSET ((GREATEST(sqlc.arg('page')::int, 1) - 1) * sqlc.arg('page_size')::int);

-- name: CountOrgsAdmin :one
SELECT count(*)::bigint AS total
FROM orgs o
LEFT JOIN accounts owner ON owner.id = o.owner_account_id
WHERE (sqlc.narg('search')::text IS NULL
       OR o.name ILIKE '%' || sqlc.narg('search')::text || '%'
       OR o.slug ILIKE '%' || sqlc.narg('search')::text || '%'
       OR owner.username ILIKE '%' || sqlc.narg('search')::text || '%')
  AND (sqlc.narg('status')::text IS NULL OR o.status = sqlc.narg('status')::text);

-- name: GetOrgByID :one
SELECT
  o.id::text AS id,
  o.name,
  o.slug,
  o.status,
  o.seat_limit,
  o.owner_account_id::text AS owner_account_id,
  COALESCE(owner.username, '')::text AS owner_username,
  COALESCE(owner.display_name, '')::text AS owner_display_name,
  (COALESCE(o.created_by::text, ''))::text AS created_by,
  o.dissolved_at,
  o.created_at,
  o.updated_at
FROM orgs o
LEFT JOIN accounts owner ON owner.id = o.owner_account_id
WHERE o.id = sqlc.arg('org_id')::text::uuid;

-- name: LockOrgSeats :exec
SELECT pg_advisory_xact_lock(hashtextextended('org-seats:' || sqlc.arg('org_id')::text, 0));

-- name: CreateOrg :one
INSERT INTO orgs (name, slug, status, owner_account_id, seat_limit, created_by)
VALUES (sqlc.arg('name')::text, sqlc.narg('slug')::text, 'active',
        sqlc.arg('owner_account_id')::text::uuid, sqlc.narg('seat_limit')::int,
        sqlc.narg('created_by')::text::uuid)
RETURNING id::text AS id, name, slug, status, seat_limit, owner_account_id::text AS owner_account_id, created_at;

-- name: UpdateOrgProfile :one
UPDATE orgs
SET name = sqlc.arg('name')::text,
    slug = sqlc.narg('slug')::text,
    seat_limit = sqlc.narg('seat_limit')::int,
    updated_at = now()
WHERE id = sqlc.arg('org_id')::text::uuid
RETURNING id::text AS id, name, slug, status, seat_limit, updated_at;

-- name: SetOrgStatus :one
UPDATE orgs
SET status = sqlc.arg('status')::text,
    dissolved_at = CASE WHEN sqlc.arg('status')::text = 'dissolved' THEN now() ELSE NULL END,
    dissolved_by = CASE WHEN sqlc.arg('status')::text = 'dissolved' THEN sqlc.narg('actor_id')::text::uuid ELSE NULL END,
    updated_at = now()
WHERE id = sqlc.arg('org_id')::text::uuid
  AND status <> 'dissolved'
RETURNING id::text AS id, status, updated_at;

-- name: SetOrgOwner :one
UPDATE orgs
SET owner_account_id = sqlc.arg('owner_account_id')::text::uuid,
    updated_at = now()
WHERE id = sqlc.arg('org_id')::text::uuid
RETURNING id::text AS id, owner_account_id::text AS owner_account_id;

-- name: GetOrgMember :one
SELECT om.org_id::text, om.account_id::text, om.role, om.status, om.expires_at
FROM org_members om
WHERE om.org_id = sqlc.arg('org_id')::text::uuid
  AND om.account_id = sqlc.arg('account_id')::text::uuid;

-- name: ListOrgMembers :many
SELECT
  om.org_id::text AS org_id,
  om.account_id::text AS account_id,
  a.username,
  a.display_name,
  a.realm,
  a.actor_kind,
  a.status AS account_status,
  om.role,
  om.status,
  om.expires_at,
  om.joined_at
FROM org_members om
JOIN accounts a ON a.id = om.account_id
WHERE om.org_id = sqlc.arg('org_id')::text::uuid
ORDER BY CASE om.role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 ELSE 2 END,
         om.joined_at ASC, om.account_id;

-- name: CountOrgActiveSeats :one
SELECT count(*)::int AS seats
FROM org_members
WHERE org_id = sqlc.arg('org_id')::text::uuid
  AND status = 'active'
  AND (expires_at IS NULL OR expires_at > now());

-- name: AddOrgMember :one
INSERT INTO org_members (org_id, account_id, role, status, invited_by, expires_at)
VALUES (sqlc.arg('org_id')::text::uuid, sqlc.arg('account_id')::text::uuid,
        sqlc.arg('role')::text, 'active', sqlc.narg('invited_by')::text::uuid,
        sqlc.narg('expires_at')::timestamptz)
ON CONFLICT (org_id, account_id) DO UPDATE
  SET role = EXCLUDED.role, status = 'active', expires_at = EXCLUDED.expires_at, updated_at = now()
RETURNING org_id::text AS org_id, account_id::text AS account_id, role, status;

-- name: UpdateOrgMemberRole :one
UPDATE org_members
SET role = sqlc.arg('role')::text, updated_at = now()
WHERE org_id = sqlc.arg('org_id')::text::uuid
  AND account_id = sqlc.arg('account_id')::text::uuid
  AND role <> 'owner'
RETURNING org_id::text AS org_id, account_id::text AS account_id, role;

-- name: RemoveOrgMember :execrows
DELETE FROM org_members
WHERE org_id = sqlc.arg('org_id')::text::uuid
  AND account_id = sqlc.arg('account_id')::text::uuid
  AND role <> 'owner';

-- name: DeleteOrgMembersAll :execrows
DELETE FROM org_members WHERE org_id = sqlc.arg('org_id')::text::uuid;

-- name: DeleteOrgInvitationsAll :execrows
DELETE FROM org_invitations WHERE org_id = sqlc.arg('org_id')::text::uuid;

-- name: RevokeOrgAppAuthorizations :execrows
UPDATE app_authorizations
SET status = 'revoked', revoked_at = now()
WHERE org_id = sqlc.arg('org_id')::text::uuid AND status = 'active';

-- name: DeleteOrgCapabilityAppGrants :execrows
DELETE FROM org_capability_grants
WHERE org_id = sqlc.arg('org_id')::text::uuid
  AND app_key = sqlc.arg('app_key')::text
  AND source = 'app';

-- name: ListOrgCapabilityGrants :many
SELECT
  g.id::text AS id,
  g.org_id::text AS org_id,
  g.capability_slug AS slug,
  d.name,
  g.source,
  (COALESCE(g.template_id::text, ''))::text AS template_id,
  g.app_key,
  g.expires_at,
  g.created_at
FROM org_capability_grants g
JOIN capability_definitions d ON d.slug = g.capability_slug
WHERE g.org_id = sqlc.arg('org_id')::text::uuid
ORDER BY d.group_key, g.capability_slug;

-- name: UpsertOrgCapabilityGrants :exec
INSERT INTO org_capability_grants (org_id, capability_slug, source, template_id, app_key, expires_at, granted_by)
SELECT sqlc.arg('org_id')::text::uuid, r.slug, r.source, r.template_id::uuid, r.app_key, r.expires_at, sqlc.narg('granted_by')::text::uuid
FROM jsonb_to_recordset(sqlc.arg('grants')::jsonb) AS r(slug text, source text, template_id text, app_key text, expires_at timestamptz)
ON CONFLICT (org_id, capability_slug) DO UPDATE
  SET source = EXCLUDED.source,
      template_id = EXCLUDED.template_id,
      app_key = EXCLUDED.app_key,
      expires_at = EXCLUDED.expires_at,
      granted_by = EXCLUDED.granted_by;

-- name: InsertOrgCapabilityGrantsIfAbsent :exec
-- Append-mode template apply: keep any existing baseline row (manual/template/app)
-- untouched; only missing slugs are inserted.
INSERT INTO org_capability_grants (org_id, capability_slug, source, template_id, app_key, expires_at, granted_by)
SELECT sqlc.arg('org_id')::text::uuid, r.slug, r.source, r.template_id::uuid, r.app_key, r.expires_at, sqlc.narg('granted_by')::text::uuid
FROM jsonb_to_recordset(sqlc.arg('grants')::jsonb) AS r(slug text, source text, template_id text, app_key text, expires_at timestamptz)
ON CONFLICT (org_id, capability_slug) DO NOTHING;

-- name: UpsertOrgManualCapabilityGrants :exec
-- Admin manual grant: never overwrite template/app baseline source; only refresh
-- expires_at/granted_by when the existing row is itself manual.
INSERT INTO org_capability_grants (org_id, capability_slug, source, template_id, app_key, expires_at, granted_by)
SELECT sqlc.arg('org_id')::text::uuid, r.slug, r.source, r.template_id::uuid, r.app_key, r.expires_at, sqlc.narg('granted_by')::text::uuid
FROM jsonb_to_recordset(sqlc.arg('grants')::jsonb) AS r(slug text, source text, template_id text, app_key text, expires_at timestamptz)
ON CONFLICT (org_id, capability_slug) DO UPDATE
  SET expires_at = EXCLUDED.expires_at,
      granted_by = EXCLUDED.granted_by
  WHERE org_capability_grants.source = 'manual';

-- name: UpsertOrgTemplateCapabilityGrants :exec
-- Template replace writes template source for manual/template rows, but keeps
-- app-sourced rows untouched (application layer is separate from template layer).
INSERT INTO org_capability_grants (org_id, capability_slug, source, template_id, app_key, expires_at, granted_by)
SELECT sqlc.arg('org_id')::text::uuid, r.slug, r.source, r.template_id::uuid, r.app_key, r.expires_at, sqlc.narg('granted_by')::text::uuid
FROM jsonb_to_recordset(sqlc.arg('grants')::jsonb) AS r(slug text, source text, template_id text, app_key text, expires_at timestamptz)
ON CONFLICT (org_id, capability_slug) DO UPDATE
  SET source = EXCLUDED.source,
      template_id = EXCLUDED.template_id,
      app_key = EXCLUDED.app_key,
      expires_at = EXCLUDED.expires_at,
      granted_by = EXCLUDED.granted_by
  WHERE org_capability_grants.source <> 'app';

-- name: DeleteOrgTemplateCapabilityGrantsNotIn :execrows
-- Template replace removes manual/template rows outside the template subset;
-- app-sourced rows are preserved (separate layer).
DELETE FROM org_capability_grants
WHERE org_id = sqlc.arg('org_id')::text::uuid
  AND source <> 'app'
  AND NOT (capability_slug = ANY(sqlc.arg('keep_slugs')::text[]));

-- name: DeleteOrgManualCapabilityGrantsNotIn :execrows
-- Replacing the admin manual grant set only removes manual rows; template/app
-- baselines are never deleted by the manual set operation.
DELETE FROM org_capability_grants
WHERE org_id = sqlc.arg('org_id')::text::uuid
  AND source = 'manual'
  AND NOT (capability_slug = ANY(sqlc.arg('keep_slugs')::text[]));

-- name: DeleteOrgCapabilityGrantsNotIn :execrows
DELETE FROM org_capability_grants
WHERE org_id = sqlc.arg('org_id')::text::uuid
  AND NOT (capability_slug = ANY(sqlc.arg('keep_slugs')::text[]));

-- name: DeleteOrgCapabilityGrantBySlug :execrows
DELETE FROM org_capability_grants
WHERE org_id = sqlc.arg('org_id')::text::uuid
  AND capability_slug = sqlc.arg('slug')::text;

-- name: ListOrgInvitations :many
SELECT
  i.id::text AS id,
  i.org_id::text AS org_id,
  i.code_hint,
  i.target_username,
  i.target_email,
  i.role,
  (COALESCE(i.template_id::text, ''))::text AS template_id,
  i.status,
  i.used_count,
  i.max_uses,
  i.expires_at,
  i.created_at,
  (COALESCE(i.created_by::text, ''))::text AS created_by
FROM org_invitations i
WHERE i.org_id = sqlc.arg('org_id')::text::uuid
ORDER BY i.created_at DESC, i.id DESC;

-- name: InsertOrgInvitation :one
INSERT INTO org_invitations (org_id, code_hash, code_hint, target_username, target_email, role,
                             template_id, expires_at, max_uses, created_by)
VALUES (sqlc.arg('org_id')::text::uuid, sqlc.arg('code_hash')::text, sqlc.arg('code_hint')::text,
        sqlc.narg('target_username')::text, sqlc.narg('target_email')::text, sqlc.arg('role')::text,
        sqlc.narg('template_id')::text::uuid, sqlc.arg('expires_at')::timestamptz,
        sqlc.arg('max_uses')::int, sqlc.narg('created_by')::text::uuid)
RETURNING id::text AS id, org_id::text AS org_id, role, status, used_count, max_uses, expires_at, created_at;

-- name: GetOrgInvitationForUpdateByHash :one
SELECT
  i.id::text AS id, i.org_id::text AS org_id, i.role, (COALESCE(i.template_id::text, ''))::text AS template_id,
  i.status, i.used_count, i.max_uses, i.expires_at,
  i.target_username, i.target_email
FROM org_invitations i
WHERE i.code_hash = sqlc.arg('code_hash')::text
FOR UPDATE;

-- name: IncrementOrgInvitationUsedCount :one
UPDATE org_invitations
SET used_count = used_count + 1, updated_at = now()
WHERE id = sqlc.arg('id')::text::uuid
  AND status = 'active'
  AND used_count < max_uses
  AND expires_at > now()
RETURNING id::text AS id, used_count, max_uses;

-- name: RevokeOrgInvitation :one
UPDATE org_invitations
SET status = 'revoked', updated_at = now()
WHERE id = sqlc.arg('id')::text::uuid
  AND org_id = sqlc.arg('org_id')::text::uuid
  AND status = 'active'
RETURNING id::text AS id, org_id::text AS org_id, status, updated_at;

-- ── app catalog ─────────────────────────────────────────────────────────────

-- name: ListApplications :many
SELECT
  a.id::text AS id, a.key, a.name, a.description, a.category, a.entry_route,
  a.visible_realms, (COALESCE(a.default_template_id::text, ''))::text AS default_template_id,
  a.allowed_capabilities, a.status, a.created_at, a.updated_at,
  (SELECT count(*)::int FROM app_state_subjects s WHERE s.app_id = a.id) AS beta_subject_count,
  (SELECT count(*)::int FROM app_authorizations z WHERE z.app_id = a.id AND z.status = 'active') AS authorization_count
FROM applications a
ORDER BY CASE a.category WHEN 'product' THEN 0 WHEN 'integration' THEN 1 WHEN 'module' THEN 2 ELSE 3 END,
         a.key;

-- name: GetApplicationByKey :one
SELECT
  a.id::text AS id, a.key, a.name, a.description, a.category, a.entry_route,
  a.visible_realms, (COALESCE(a.default_template_id::text, ''))::text AS default_template_id,
  a.allowed_capabilities, a.status, a.created_at, a.updated_at,
  (SELECT count(*)::int FROM app_state_subjects s WHERE s.app_id = a.id) AS beta_subject_count,
  (SELECT count(*)::int FROM app_authorizations z WHERE z.app_id = a.id AND z.status = 'active') AS authorization_count
FROM applications a
WHERE a.key = sqlc.arg('key')::text;

-- name: UpdateApplication :one
UPDATE applications
SET name = sqlc.arg('name')::text,
    description = sqlc.arg('description')::text,
    category = sqlc.arg('category')::text,
    entry_route = sqlc.arg('entry_route')::text,
    visible_realms = sqlc.arg('visible_realms')::text[],
    default_template_id = sqlc.narg('default_template_id')::text::uuid,
    allowed_capabilities = sqlc.arg('allowed_capabilities')::text[],
    status = sqlc.arg('status')::text,
    updated_at = now()
WHERE key = sqlc.arg('key')::text
RETURNING id::text AS id, key, name, description, category, entry_route, visible_realms,
          (COALESCE(default_template_id::text, ''))::text AS default_template_id, allowed_capabilities, status,
          created_at, updated_at;

-- name: SetApplicationStatus :one
UPDATE applications
SET status = sqlc.arg('status')::text, updated_at = now()
WHERE key = sqlc.arg('key')::text
RETURNING id::text AS id, key, status, updated_at;



-- name: AddAppStateSubject :exec
INSERT INTO app_state_subjects (app_id, subject_type, subject_id, created_by)
VALUES (sqlc.arg('app_id')::text::uuid, sqlc.arg('subject_type')::text, sqlc.arg('subject_id')::text::uuid,
        sqlc.narg('created_by')::text::uuid)
ON CONFLICT (app_id, subject_type, subject_id) DO NOTHING;

-- name: RemoveAppStateSubject :execrows
DELETE FROM app_state_subjects
WHERE app_id = sqlc.arg('app_id')::text::uuid
  AND subject_type = sqlc.arg('subject_type')::text
  AND subject_id = sqlc.arg('subject_id')::text::uuid;

-- name: IsSubjectInAppBetaList :one
SELECT EXISTS (
  SELECT 1 FROM app_state_subjects s
  JOIN applications ap ON ap.id = s.app_id
  WHERE ap.key = sqlc.arg('app_key')::text
    AND (
      (s.subject_type = 'account' AND s.subject_id = sqlc.arg('account_id')::text::uuid)
      OR (s.subject_type = 'org' AND EXISTS (
        SELECT 1 FROM org_members om
        JOIN orgs o ON o.id = om.org_id
        WHERE om.org_id = s.subject_id AND om.account_id = sqlc.arg('account_id')::text::uuid
          AND om.status = 'active' AND (om.expires_at IS NULL OR om.expires_at > now())
          AND o.status = 'active'
      ))
    )
)::boolean AS present;

-- name: ListAppAuthorizationsForAccount :many
SELECT
  z.id::text AS id, z.app_id::text AS app_id, ap.key AS app_key, ap.name AS app_name,
  (COALESCE(z.account_id::text, ''))::text AS account_id, (COALESCE(z.org_id::text, ''))::text AS org_id,
  z.status, z.source, (COALESCE(z.template_id::text, ''))::text AS template_id, (COALESCE(z.granted_by::text, ''))::text AS granted_by,
  z.created_at, z.revoked_at
FROM app_authorizations z
JOIN applications ap ON ap.id = z.app_id
WHERE z.account_id = sqlc.arg('account_id')::text::uuid
  AND z.status = 'active'
ORDER BY z.created_at DESC;

-- name: ListAppAuthorizationsForOrg :many
SELECT
  z.id::text AS id, z.app_id::text AS app_id, ap.key AS app_key, ap.name AS app_name, ap.status AS app_status,
  z.org_id::text AS org_id, z.status, z.source, (COALESCE(z.template_id::text, ''))::text AS template_id,
  (COALESCE(z.granted_by::text, ''))::text AS granted_by, z.created_at
FROM app_authorizations z
JOIN applications ap ON ap.id = z.app_id
WHERE z.org_id = sqlc.arg('org_id')::text::uuid
  AND z.status = 'active'
ORDER BY z.created_at DESC;

-- name: HasActiveAppAuthorization :one
SELECT EXISTS (
  SELECT 1 FROM app_authorizations z
  JOIN applications ap ON ap.id = z.app_id
  WHERE ap.key = sqlc.arg('app_key')::text
    AND z.status = 'active'
    AND (
      z.account_id = sqlc.arg('account_id')::text::uuid
      OR (z.org_id IS NOT NULL AND EXISTS (
        SELECT 1 FROM org_members om
        JOIN orgs o ON o.id = om.org_id
        WHERE om.org_id = z.org_id AND om.account_id = sqlc.arg('account_id')::text::uuid
          AND om.status = 'active' AND (om.expires_at IS NULL OR om.expires_at > now())
          AND o.status = 'active'
      ))
    )
)::boolean AS present;

-- name: InsertAppAuthorization :one
INSERT INTO app_authorizations (app_id, account_id, org_id, status, source, template_id, granted_by)
VALUES (sqlc.arg('app_id')::text::uuid, sqlc.narg('account_id')::text::uuid,
        sqlc.narg('org_id')::text::uuid, 'active', sqlc.arg('source')::text,
        sqlc.narg('template_id')::text::uuid, sqlc.narg('granted_by')::text::uuid)
ON CONFLICT DO NOTHING
RETURNING id::text AS id, app_id::text AS app_id, (COALESCE(account_id::text, ''))::text AS account_id, (COALESCE(org_id::text, ''))::text AS org_id, status, created_at;

-- name: RevokeAppAuthorizationBySubject :execrows
UPDATE app_authorizations
SET status = 'revoked', revoked_at = now()
WHERE app_id = sqlc.arg('app_id')::text::uuid
  AND status = 'active'
  AND ((sqlc.narg('account_id')::text IS NOT NULL AND account_id = sqlc.narg('account_id')::text::uuid)
    OR (sqlc.narg('org_id')::text IS NOT NULL AND org_id = sqlc.narg('org_id')::text::uuid));

-- name: RevokeAppAuthorizationsForAccountApp :execrows
UPDATE app_authorizations
SET status = 'revoked', revoked_at = now()
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND app_id = sqlc.arg('app_id')::text::uuid
  AND status = 'active';

-- ── permission templates ────────────────────────────────────────────────────

-- name: ListPermissionTemplates :many
SELECT
  t.id::text AS id, t.name, t.description, t.scope, t.slugs, t.builtin,
  (COALESCE(t.created_by::text, ''))::text AS created_by, t.created_at, t.updated_at
FROM permission_templates t
ORDER BY t.builtin DESC, t.scope, t.name;

-- name: GetPermissionTemplateByID :one
SELECT
  t.id::text AS id, t.name, t.description, t.scope, t.slugs, t.builtin,
  (COALESCE(t.created_by::text, ''))::text AS created_by, t.created_at, t.updated_at
FROM permission_templates t
WHERE t.id = sqlc.arg('id')::text::uuid;

-- name: InsertPermissionTemplate :one
INSERT INTO permission_templates (name, description, scope, slugs, builtin, created_by)
VALUES (sqlc.arg('name')::text, sqlc.arg('description')::text, sqlc.arg('scope')::text,
        sqlc.arg('slugs')::text[], false, sqlc.narg('created_by')::text::uuid)
RETURNING id::text AS id, name, description, scope, slugs, builtin, created_at, updated_at;

-- name: UpdatePermissionTemplate :one
UPDATE permission_templates
SET name = sqlc.arg('name')::text,
    description = sqlc.arg('description')::text,
    scope = sqlc.arg('scope')::text,
    slugs = sqlc.arg('slugs')::text[],
    updated_at = now()
WHERE id = sqlc.arg('id')::text::uuid
  AND builtin = false
RETURNING id::text AS id, name, description, scope, slugs, builtin, created_at, updated_at;

-- name: DeletePermissionTemplate :execrows
DELETE FROM permission_templates WHERE id = sqlc.arg('id')::text::uuid AND builtin = false;

-- name: CountPermissionTemplateRefs :one
SELECT
  (SELECT count(*)::int FROM invite_registrations WHERE template_id = sqlc.arg('id')::text::uuid) AS invite_refs,
  (SELECT count(*)::int FROM applications WHERE default_template_id = sqlc.arg('id')::text::uuid) AS app_refs,
  (SELECT count(*)::int FROM org_invitations WHERE template_id = sqlc.arg('id')::text::uuid) AS org_invite_refs,
  (SELECT count(*)::int FROM capability_grants WHERE template_id = sqlc.arg('id')::text::uuid) AS grant_refs;

-- ── customers ───────────────────────────────────────────────────────────────

-- name: ListCustomersAdmin :many
SELECT
  a.id::text AS id,
  a.username,
  a.display_name,
  a.status,
  a.must_change_password,
  a.created_via,
  a.created_at,
  (SELECT count(*)::int FROM org_members om JOIN orgs o ON o.id = om.org_id
    WHERE om.account_id = a.id AND om.status = 'active' AND o.status <> 'dissolved') AS org_count,
  EXISTS (SELECT 1 FROM orgs o2 WHERE o2.owner_account_id = a.id AND o2.status <> 'dissolved') AS is_org_owner
FROM accounts a
WHERE a.realm = 'external'
  AND (sqlc.narg('search')::text IS NULL
       OR a.username ILIKE '%' || sqlc.narg('search')::text || '%'
       OR a.display_name ILIKE '%' || sqlc.narg('search')::text || '%')
  AND (sqlc.narg('status')::text IS NULL OR a.status = sqlc.narg('status')::text)
ORDER BY a.created_at DESC, a.id DESC
LIMIT sqlc.arg('page_size')::int
OFFSET ((GREATEST(sqlc.arg('page')::int, 1) - 1) * sqlc.arg('page_size')::int);

-- name: CountCustomersAdmin :one
SELECT count(*)::bigint AS total
FROM accounts a
WHERE a.realm = 'external'
  AND (sqlc.narg('search')::text IS NULL
       OR a.username ILIKE '%' || sqlc.narg('search')::text || '%'
       OR a.display_name ILIKE '%' || sqlc.narg('search')::text || '%')
  AND (sqlc.narg('status')::text IS NULL OR a.status = sqlc.narg('status')::text);

-- name: OrgMembershipForAccount :many
SELECT
  o.id::text AS id, o.name, o.status, om.role, om.status AS member_status,
  (o.owner_account_id = om.account_id) AS is_owner
FROM org_members om
JOIN orgs o ON o.id = om.org_id
WHERE om.account_id = sqlc.arg('account_id')::text::uuid
  AND om.status = 'active' AND (om.expires_at IS NULL OR om.expires_at > now())
  AND o.status <> 'dissolved'
ORDER BY o.created_at DESC;

-- name: LinkContactSubmissionCustomer :one
UPDATE contact_submissions
SET customer_account_id = sqlc.narg('account_id')::text::uuid,
    customer_converted_at = COALESCE(customer_converted_at, now()),
    customer_created_via = COALESCE(customer_created_via, sqlc.arg('created_via')::text),
    updated_at = now()
WHERE id = sqlc.arg('submission_id')::text::uuid
RETURNING id::text AS id, (COALESCE(customer_account_id::text, ''))::text AS customer_account_id,
          (COALESCE(customer_created_via, ''))::text AS customer_created_via, customer_converted_at;

-- name: GetContactSubmissionByID :one
SELECT id::text, source, company, industry, contact_name, contact, status, created_at,
       (COALESCE(customer_account_id::text, ''))::text AS customer_account_id,
       (COALESCE(customer_created_via, ''))::text AS customer_created_via, customer_converted_at
FROM contact_submissions
WHERE id = sqlc.arg('id')::text::uuid;

-- ── role / status changes ───────────────────────────────────────────────────

-- name: UpdateAccountContact :one
UPDATE accounts
SET contact_name = sqlc.narg('contact_name')::text,
    contact_email = sqlc.narg('contact_email')::text,
    contact_phone = sqlc.narg('contact_phone')::text,
    updated_at = now()
WHERE id = sqlc.arg('account_id')::text::uuid
RETURNING id::text AS id, contact_name, contact_email, contact_phone;

-- name: ListAccountAppCandidates :many
SELECT
  a.key, a.name, a.category, a.entry_route, a.visible_realms, a.status,
  a.allowed_capabilities, a.description
FROM applications a
ORDER BY a.key;


-- name: RevertExternalAppAccess :execrows
UPDATE capability_grants
SET expires_at = now()
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND app_key = sqlc.arg('app_key')::text
  AND source = 'app'
  AND (expires_at IS NULL OR expires_at > now());

-- name: RevokeChatSessionsForExternalAccounts :execrows
UPDATE chat_sessions
SET revoked_at = now()
WHERE revoked_at IS NULL
  AND account_id IN (SELECT id FROM accounts WHERE realm = 'external');

-- name: RevokeTokenAPIMemberAccessByAccount :execrows
UPDATE token_api_codes
SET status = 'revoked', revoked_at = COALESCE(revoked_at, now()), updated_at = now()
WHERE kind = 'member' AND member_account_id = sqlc.arg('account_id')::text::uuid
  AND status = 'active';

-- name: DeleteTokenAPIMemberTokensForExternalAccounts :execrows
DELETE FROM token_api_member_tokens
WHERE member_account_id IN (SELECT id FROM accounts WHERE realm = 'external');

-- name: ListExternalMemberAccountIDs :many
SELECT DISTINCT member_account_id::text AS account_id
FROM token_api_codes c
JOIN accounts a ON a.id = c.member_account_id
WHERE c.kind = 'member' AND a.realm = 'external';

-- name: ListExternalAccountsAffectedByApp :one
SELECT
  (SELECT count(*)::int FROM accounts WHERE realm = 'external') AS external_accounts;


-- name: IsAppAvailableToAccount :one
-- Runtime availability per app-catalog matrix (status x realm + beta list +
-- active app authorization / org authorization + public_on capability rule).
SELECT
  ap.key,
  ap.status,
  ap.visible_realms,
  ap.allowed_capabilities,
  (ap.id IS NOT NULL AND (
    (ap.status IN ('beta', 'public_on') AND EXISTS (
      SELECT 1 FROM app_state_subjects s
      WHERE s.app_id = ap.id AND (
        (s.subject_type = 'account' AND s.subject_id = sqlc.arg('account_id')::text::uuid)
        OR (s.subject_type = 'org' AND EXISTS (
          SELECT 1 FROM org_members om JOIN orgs o ON o.id = om.org_id
          WHERE om.org_id = s.subject_id AND om.account_id = sqlc.arg('account_id')::text::uuid
            AND om.status = 'active' AND (om.expires_at IS NULL OR om.expires_at > now())
            AND o.status = 'active'))
      )
    ))
    OR (ap.status = 'public_on' AND EXISTS (
      SELECT 1 FROM capability_grants g
      WHERE g.account_id = sqlc.arg('account_id')::text::uuid
        AND g.capability_slug = ANY(ap.allowed_capabilities)
        AND (g.expires_at IS NULL OR g.expires_at > now())
    ))
    OR (ap.status = 'public_on' AND EXISTS (
      SELECT 1 FROM org_capability_grants og
      JOIN orgs o ON o.id = og.org_id AND o.status = 'active'
      JOIN org_members om ON om.org_id = o.id AND om.account_id = sqlc.arg('account_id')::text::uuid
        AND om.status = 'active' AND (om.expires_at IS NULL OR om.expires_at > now())
      WHERE og.capability_slug = ANY(ap.allowed_capabilities)
        AND (og.expires_at IS NULL OR og.expires_at > now())
    ))
  )) AS allowed_by_state
FROM applications ap
WHERE ap.key = sqlc.arg('app_key')::text;

-- name: ListPermissionTemplateRowsForApply :many
SELECT id::text AS id, name, scope, slugs, builtin
FROM permission_templates
ORDER BY builtin DESC, scope, name;

-- name: GetPermissionTemplateForUpdate :one
SELECT id::text AS id, name, description, scope, slugs, builtin
FROM permission_templates
WHERE id = sqlc.arg('id')::text::uuid
FOR UPDATE;

-- name: ListApplicationAllowedCapabilities :one
SELECT key, name, status, visible_realms, allowed_capabilities,
       (COALESCE(default_template_id::text, ''))::text AS default_template_id
FROM applications
WHERE key = sqlc.arg('key')::text;

-- name: UpsertAppGrantsForSubject :exec
INSERT INTO capability_grants (account_id, capability_slug, source, template_id, app_key, expires_at, granted_by, created_at)
SELECT sqlc.arg('account_id')::text::uuid, r.slug, 'app', sqlc.narg('template_id')::text::uuid,
       sqlc.arg('app_key')::text, r.expires_at, sqlc.narg('granted_by')::text::uuid, now()
FROM jsonb_to_recordset(sqlc.arg('slugs')::jsonb) AS r(slug text, expires_at timestamptz)
ON CONFLICT (account_id, capability_slug) DO UPDATE
  SET source = 'app', template_id = EXCLUDED.template_id, app_key = EXCLUDED.app_key,
      expires_at = EXCLUDED.expires_at, granted_by = EXCLUDED.granted_by;

-- name: DeleteAppGrantsForAccount :execrows
DELETE FROM capability_grants
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND app_key = sqlc.arg('app_key')::text
  AND source = 'app';

-- name: OrgAppGrantSlugs :many
SELECT capability_slug AS slug FROM org_capability_grants
WHERE org_id = sqlc.arg('org_id')::text::uuid AND app_key = sqlc.arg('app_key')::text;

-- name: UpsertOrgAppGrants :exec
-- App grant only adds missing rows with source='app'; an existing template/manual
-- baseline row is preserved (never rewritten to source='app').
INSERT INTO org_capability_grants (org_id, capability_slug, source, app_key, granted_by)
SELECT sqlc.arg('org_id')::text::uuid, r.slug, 'app', sqlc.arg('app_key')::text, sqlc.narg('granted_by')::text::uuid
FROM jsonb_array_elements_text(sqlc.arg('slugs')::jsonb) AS r(slug)
ON CONFLICT (org_id, capability_slug) DO NOTHING;

-- name: TemplateSlugNames :many
SELECT slug FROM capability_definitions WHERE slug = ANY(sqlc.arg('slugs')::text[]);

-- name: ListDirectGrantsByAccountForApply :many
SELECT capability_slug AS slug, source, (COALESCE(template_id::text, ''))::text AS template_id, app_key, expires_at
FROM capability_grants
WHERE account_id = sqlc.arg('account_id')::text::uuid
ORDER BY capability_slug;

-- name: ReplaceTemplateGrantsForAccount :exec
DELETE FROM capability_grants
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND capability_slug = ANY(sqlc.arg('slugs')::text[]);

-- name: SetCapabilityGrantTemplateForSlugs :exec
UPDATE capability_grants
SET template_id = sqlc.arg('template_id')::text::uuid
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND capability_slug = ANY(sqlc.arg('slugs')::text[]);

-- name: ListTemplateSlugsByAccount :many
SELECT capability_slug AS slug FROM capability_grants
WHERE account_id = sqlc.arg('account_id')::text::uuid
ORDER BY capability_slug;

-- name: InsertAppGrantsForAccount :exec
-- App grant only inserts missing rows with source='app'; template/manual baseline
-- rows are preserved so revoking the app never deletes the baseline.
INSERT INTO capability_grants (account_id, capability_slug, source, template_id, app_key, granted_by, created_at)
SELECT sqlc.arg('account_id')::text::uuid, r.slug, 'app', sqlc.narg('template_id')::text::uuid,
       sqlc.arg('app_key')::text, sqlc.narg('granted_by')::text::uuid, now()
FROM jsonb_array_elements_text(sqlc.arg('slugs')::jsonb) AS r(slug)
ON CONFLICT (account_id, capability_slug) DO NOTHING;

-- name: RevokeOIDCExternalAccessTokensByClient :execrows
UPDATE oidc_access_tokens t
SET revoked_at = COALESCE(t.revoked_at, now()), revocation_reason = sqlc.arg('reason')::text
WHERE t.revoked_at IS NULL AND t.client_id = sqlc.arg('client_id')::text
  AND EXISTS (SELECT 1 FROM accounts a WHERE a.id = t.account_id AND a.realm = 'external');

-- name: RevokeOIDCExternalRefreshTokensByClient :execrows
UPDATE oidc_refresh_tokens t
SET revoked_at = COALESCE(t.revoked_at, now()), revoked_reason = sqlc.arg('reason')::text
WHERE t.revoked_at IS NULL AND t.client_id = sqlc.arg('client_id')::text
  AND EXISTS (SELECT 1 FROM accounts a WHERE a.id = t.account_id AND a.realm = 'external');

-- name: ListAppStateSubjects :many
SELECT s.app_id::text AS app_id, s.subject_type, s.subject_id::text AS subject_id,
       COALESCE(a.username, '')::text AS username, COALESCE(a.display_name, '')::text AS display_name,
       COALESCE(o.name, '')::text AS org_name, s.created_at
FROM app_state_subjects s
LEFT JOIN accounts a ON s.subject_type = 'account' AND a.id = s.subject_id
LEFT JOIN orgs o ON s.subject_type = 'org' AND o.id = s.subject_id
WHERE (sqlc.narg('app_id')::text IS NULL OR s.app_id = sqlc.narg('app_id')::text::uuid)
ORDER BY s.created_at DESC;

-- name: GetContactSubmissionForUpdate :one
SELECT id::text, contact_name,
       (COALESCE(customer_account_id::text, ''))::text AS customer_account_id,
       (COALESCE(customer_created_via, ''))::text AS customer_created_via
FROM contact_submissions
WHERE id = sqlc.arg('id')::text::uuid
FOR UPDATE;

-- ── org creation requests ───────────────────────────────────────────────────

-- name: ListOrgCreationRequestsByRequester :many
SELECT
  r.id::text AS id, r.requester_account_id::text AS requester_account_id,
  r.name, r.note, r.status, (COALESCE(r.reviewed_by::text, ''))::text AS reviewed_by, r.reviewed_at,
  r.reject_reason, (COALESCE(r.org_id::text, ''))::text AS org_id, r.created_at, r.updated_at
FROM org_creation_requests r
WHERE r.requester_account_id = sqlc.arg('account_id')::text::uuid
ORDER BY r.created_at DESC, r.id DESC;

-- name: InsertOrgCreationRequest :one
INSERT INTO org_creation_requests (requester_account_id, name, note)
VALUES (sqlc.arg('requester_account_id')::text::uuid, sqlc.arg('name')::text, sqlc.narg('note')::text)
RETURNING id::text AS id, requester_account_id::text AS requester_account_id, name, note, status,
          (COALESCE(reviewed_by::text, ''))::text AS reviewed_by, reviewed_at, reject_reason, (COALESCE(org_id::text, ''))::text AS org_id, created_at, updated_at;

-- name: WithdrawOrgCreationRequest :one
UPDATE org_creation_requests
SET status = 'withdrawn', updated_at = now()
WHERE id = sqlc.arg('id')::text::uuid
  AND requester_account_id = sqlc.arg('account_id')::text::uuid
  AND status = 'pending'
RETURNING id::text AS id, status, updated_at;

-- name: GetOrgCreationRequest :one
SELECT
  r.id::text AS id, r.requester_account_id::text AS requester_account_id,
  r.name, r.note, r.status, (COALESCE(r.reviewed_by::text, ''))::text AS reviewed_by, r.reviewed_at,
  r.reject_reason, (COALESCE(r.org_id::text, ''))::text AS org_id, r.created_at, r.updated_at
FROM org_creation_requests r
WHERE r.id = sqlc.arg('id')::text::uuid;

-- name: ListOrgCreationRequestsAdmin :many
SELECT
  r.id::text AS id, r.requester_account_id::text AS requester_account_id,
  COALESCE(a.username, '')::text AS requester_username,
  COALESCE(a.display_name, '')::text AS requester_display_name,
  (COALESCE((SELECT e.address FROM account_emails e WHERE e.account_id = a.id AND e.status = 'active' AND e.is_primary LIMIT 1), ''))::text AS requester_email,
  r.name, r.note, r.status, (COALESCE(r.reviewed_by::text, ''))::text AS reviewed_by,
  COALESCE(rv.username, '')::text AS reviewed_by_username,
  r.reviewed_at, r.reject_reason, (COALESCE(r.org_id::text, ''))::text AS org_id, r.created_at, r.updated_at
FROM org_creation_requests r
LEFT JOIN accounts a ON a.id = r.requester_account_id
LEFT JOIN accounts rv ON rv.id = r.reviewed_by
WHERE (sqlc.narg('status')::text IS NULL OR r.status = sqlc.narg('status')::text)
  AND (sqlc.narg('search')::text IS NULL
       OR r.name ILIKE '%' || sqlc.narg('search')::text || '%'
       OR r.note ILIKE '%' || sqlc.narg('search')::text || '%'
       OR a.username ILIKE '%' || sqlc.narg('search')::text || '%'
       OR a.display_name ILIKE '%' || sqlc.narg('search')::text || '%')
ORDER BY r.created_at DESC, r.id DESC
LIMIT sqlc.arg('limit')::int
OFFSET GREATEST(sqlc.arg('offset')::int, 0);

-- name: CountOrgCreationRequestsAdmin :one
SELECT count(*)::bigint AS total
FROM org_creation_requests r
LEFT JOIN accounts a ON a.id = r.requester_account_id
WHERE (sqlc.narg('status')::text IS NULL OR r.status = sqlc.narg('status')::text)
  AND (sqlc.narg('search')::text IS NULL
       OR r.name ILIKE '%' || sqlc.narg('search')::text || '%'
       OR r.note ILIKE '%' || sqlc.narg('search')::text || '%'
       OR a.username ILIKE '%' || sqlc.narg('search')::text || '%'
       OR a.display_name ILIKE '%' || sqlc.narg('search')::text || '%');

-- name: ApproveOrgCreationRequest :one
UPDATE org_creation_requests
SET status = 'approved', org_id = sqlc.arg('org_id')::text::uuid,
    reviewed_by = sqlc.arg('reviewed_by')::text::uuid, reviewed_at = now(), updated_at = now()
WHERE id = sqlc.arg('id')::text::uuid AND status = 'pending'
RETURNING id::text AS id, status, org_id::text AS org_id, reviewed_by::text AS reviewed_by, reviewed_at;

-- name: RejectOrgCreationRequest :one
UPDATE org_creation_requests
SET status = 'rejected', reject_reason = sqlc.arg('reason')::text,
    reviewed_by = sqlc.arg('reviewed_by')::text::uuid, reviewed_at = now(), updated_at = now()
WHERE id = sqlc.arg('id')::text::uuid AND status = 'pending'
RETURNING id::text AS id, status, reject_reason, reviewed_by::text AS reviewed_by, reviewed_at;

-- name: CountOrgCreationRequestsByRequesterNonWithdrawn :one
SELECT count(*)::int
FROM org_creation_requests
WHERE requester_account_id = sqlc.arg('account_id')::text::uuid
  AND status <> 'withdrawn';

-- name: GetActiveWorkMailboxAddressForAccount :one
SELECT m.address
FROM mailboxes m
WHERE m.owner_account_id = sqlc.arg('account_id')::text::uuid
  AND m.owner_type = 'account'
  AND m.status = 'active'
LIMIT 1;

-- name: DemoteOrgOwnerMember :one
UPDATE org_members
SET role = sqlc.arg('role')::text, updated_at = now()
WHERE org_id = sqlc.arg('org_id')::text::uuid
  AND account_id = sqlc.arg('account_id')::text::uuid
  AND role = 'owner'
RETURNING org_id::text AS org_id, account_id::text AS account_id, role;

-- name: CountOrgsByAccount :one
SELECT count(*)::int
FROM orgs o
JOIN org_members om ON om.org_id = o.id AND om.account_id = sqlc.arg('account_id')::text::uuid
  AND om.status = 'active' AND (om.expires_at IS NULL OR om.expires_at > now())
WHERE o.status <> 'dissolved';
