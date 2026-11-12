package cmd

// Shared fixtures for the app integration command tests. Payload shapes mirror
// server/api/openapi.json (App* schemas) verbatim.

const appIssueUUID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

const appIssueFixture = `{
  "id": "` + appIssueUUID + `",
  "friendlyId": "OMNI-WEB-8",
  "projectId": 7,
  "digestOrder": 8,
  "type": "TypeError",
  "value": "Cannot read properties of undefined (reading 'x')",
  "transaction": "GET /api/orders",
  "digestedEventCount": 42,
  "storedEventCount": 40,
  "firstSeen": "2026-11-01T00:00:00Z",
  "lastSeen": "2026-11-11T00:00:00Z",
  "isResolved": false,
  "isResolvedUnconditionally": false,
  "isResolvedByNextRelease": false,
  "isMuted": false,
  "fixedAt": [],
  "eventsAt": ["v1.4.0"]
}`

const appProjectFixture = `{
  "id": 7,
  "slug": "omni-web",
  "name": "Omni Web",
  "visibility": "private",
  "digestedEventCount": 12,
  "storedEventCount": 11
}`

const appSkillCardFixture = `{
  "name": "a/b",
  "version": "1.2.0",
  "description": "Bug triage helper",
  "deliveryClass": "t1-push",
  "tags": {"domains": ["fde2e.com"], "app_ids": [], "intents": ["triage"]},
  "license": "proprietary",
  "lineage": {"origin_peer": "skills.fde2e.com", "distilled_from": [], "chain": []},
  "contentHash": "v2:abc123",
  "exec": {},
  "state": "published",
  "updatedAt": "2026-11-10T00:00:00Z",
  "createdAt": "2026-11-01T00:00:00Z",
  "revokedAt": null,
  "files": ["SKILL.md", "scripts/run.sh"],
  "scanFindings": [],
  "metadata": {}
}`

// appErrorBody builds a Hive error contract payload.
func appErrorBody(code, message string) string {
	return `{"code":"` + code + `","message":"` + message + `"}`
}
