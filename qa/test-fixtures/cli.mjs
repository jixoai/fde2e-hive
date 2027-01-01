#!/usr/bin/env node
// qa/test-fixtures/cli.mjs — standalone CLI for the test fixture harness.
//
//   node qa/test-fixtures/cli.mjs --scenario qa/test-fixtures/scenarios/example-two-accounts.json \
//        [--reveal-secrets] [--base-url http://127.0.0.1:8804] [--accounts-url https://account.fde2e.com]
//        [--env-file /path/.env]
//   node qa/test-fixtures/cli.mjs --cleanup <runId> [...]
//   node qa/test-fixtures/cli.mjs --list [...]
//   node qa/test-fixtures/cli.mjs --cleanup-expired [...]
//
// Without --reveal-secrets the printed handles have passwords/tokens masked;
// secrets are only printed when the caller explicitly asks with
// --reveal-secrets. Credentials are never printed.
import { parseArgs } from "node:util";
import {
  cleanupExpired,
  cleanupRun,
  createRun,
  formatHandles,
  listRuns,
  withFixtures,
} from "../lib/test-fixtures.mjs";

const DEFAULT_BASE_URL = "http://127.0.0.1:8804";

function usage() {
  console.log(`Usage:
  node qa/test-fixtures/cli.mjs --scenario <json-file> [--reveal-secrets]
  node qa/test-fixtures/cli.mjs --cleanup <runId>
  node qa/test-fixtures/cli.mjs --list
  node qa/test-fixtures/cli.mjs --cleanup-expired

Options:
  --base-url <url>     Hive API base URL (default ${DEFAULT_BASE_URL}; production is https://hive.fde2e.com)
  --accounts-url <url> Accounts origin for login + SSO consent (default derived from --base-url:
                       hive.fde2e.com → account.fde2e.com; local/single origin → same as --base-url)
  --env-file <path>    .env file to read HIVE_ADMIN_USERNAME/HIVE_ADMIN_PASSWORD from (never echoed)
  --reveal-secrets     Print one-time passwords/token plaintexts (off by default)
  -h, --help           Show this help

Environment:
  HIVE_ADMIN_USERNAME / HIVE_ADMIN_PASSWORD  admin credentials (alternatively --env-file)
`);
}

async function main() {
  let parsed;
  try {
    parsed = parseArgs({
      options: {
        scenario: { type: "string" },
        cleanup: { type: "string" },
        list: { type: "boolean", default: false },
        "cleanup-expired": { type: "boolean", default: false },
        "base-url": { type: "string", default: DEFAULT_BASE_URL },
        "accounts-url": { type: "string" },
        "env-file": { type: "string" },
        "reveal-secrets": { type: "boolean", default: false },
        help: { type: "boolean", short: "h", default: false },
      },
      allowPositionals: true,
    });
    const flags = parsed.values;
    if (flags.help === true || parsed.positionals.length > 0) {
      usage();
      process.exit(flags.help ? 0 : 2);
      return;
    }
    const baseUrl = flags["base-url"];
    if (!baseUrl) throw new Error("missing --base-url");
    if (flags["env-file"]) {
      // Only read an env file the caller explicitly named; never default to
      // reading a file outside the repo.
    }
    const opts = {
      baseUrl,
      accountsUrl: flags["accounts-url"] || process.env.HIVE_ACCOUNTS_URL || undefined,
      envFile: flags["env-file"],
      adminUsername: process.env.HIVE_ADMIN_USERNAME,
      adminPassword: process.env.HIVE_ADMIN_PASSWORD,
    };

    if (flags.list) {
      const result = await listRuns(opts);
      console.log(JSON.stringify(result, null, 2));
      return;
    }
    if (flags["cleanup-expired"]) {
      const result = await cleanupExpired(opts);
      console.log(JSON.stringify(result, null, 2));
      return;
    }
    if (flags.cleanup) {
      const result = await cleanupRun(flags.cleanup, opts);
      console.log(JSON.stringify(result, null, 2));
      return;
    }
    if (flags.scenario) {
      const { readFile } = await import("node:fs/promises");
      const raw = await readFile(flags.scenario, "utf8");
      const scenario = JSON.parse(raw);
      console.log("creating fixture run (will always clean up after)…");
      const run = await withFixtures(scenario, async ({ run, handles }) => {
        console.log(JSON.stringify({ run, handles: JSON.parse(formatHandles(handles, { revealSecrets: flags["reveal-secrets"] })) }, null, 2));
        console.log(`run ${run.id} created; cleaning up automatically…`);
      }, opts);
      console.log(`run ${run.id} cleaned up`);
      return;
    }
    usage();
    process.exit(2);
  } catch (err) {
    console.error(`hive-test-fixtures: ${err?.message || err}`);
    process.exit(1);
  }
}

await main();
