/* 生成物：禁手改（change hive-cli design §1 C1；生成前整体清理重写）。
 * 来源：openapi/hive.openapi.json（apps/api/src/spec/operations.ts 操作目录单一信源）。
 * 重生成：pnpm --filter @fde2e-hive/cli generate（漂移门：generate --check）。 */

import { operation as authMe } from "./_operations/authMe.ts";
import { operation as accountsSubCreate } from "./_operations/accountsSubCreate.ts";
import { operation as accountsSubList } from "./_operations/accountsSubList.ts";
import { operation as adminAccountsBan } from "./_operations/adminAccountsBan.ts";
import { operation as adminAccountsCapabilitiesGet } from "./_operations/adminAccountsCapabilitiesGet.ts";
import { operation as adminAccountsCapabilitiesGrant } from "./_operations/adminAccountsCapabilitiesGrant.ts";
import { operation as adminAccountsCapabilitiesRevoke } from "./_operations/adminAccountsCapabilitiesRevoke.ts";
import { operation as adminAccountsCapabilitiesSet } from "./_operations/adminAccountsCapabilitiesSet.ts";
import { operation as adminAccountsCreate } from "./_operations/adminAccountsCreate.ts";
import { operation as adminAccountsList } from "./_operations/adminAccountsList.ts";
import { operation as adminAccountsResetInitialPassword } from "./_operations/adminAccountsResetInitialPassword.ts";
import { operation as adminAccountsUnban } from "./_operations/adminAccountsUnban.ts";
import { operation as adminInviteRegistrationsCreate } from "./_operations/adminInviteRegistrationsCreate.ts";
import { operation as adminInviteRegistrationsList } from "./_operations/adminInviteRegistrationsList.ts";
import { operation as adminInviteRegistrationsRevoke } from "./_operations/adminInviteRegistrationsRevoke.ts";
import { operation as adminSettingsAuthGet } from "./_operations/adminSettingsAuthGet.ts";
import { operation as adminSettingsAuthSet } from "./_operations/adminSettingsAuthSet.ts";
import { operation as auditList } from "./_operations/auditList.ts";
import { operation as capabilitiesList } from "./_operations/capabilitiesList.ts";
import { operation as domainsCreate } from "./_operations/domainsCreate.ts";
import { operation as domainsList } from "./_operations/domainsList.ts";
import { operation as domainsOptions } from "./_operations/domainsOptions.ts";
import { operation as domainsRelease } from "./_operations/domainsRelease.ts";
import { operation as tokensCreate } from "./_operations/tokensCreate.ts";
import { operation as tokensList } from "./_operations/tokensList.ts";
import { operation as tokensRevoke } from "./_operations/tokensRevoke.ts";
import { operation as tunnelsCreate } from "./_operations/tunnelsCreate.ts";
import { operation as tunnelsList } from "./_operations/tunnelsList.ts";
import { operation as tunnelsOptions } from "./_operations/tunnelsOptions.ts";
import { operation as tunnelsRevoke } from "./_operations/tunnelsRevoke.ts";
import { operation as tunnelsShow } from "./_operations/tunnelsShow.ts";
import { operation as turnCredentialsGet } from "./_operations/turnCredentialsGet.ts";
import type { GeneratedOperation } from "../../lib/runtime/types.ts";

export const GENERATED_OPERATIONS: readonly GeneratedOperation[] = [
  authMe,
  accountsSubCreate,
  accountsSubList,
  adminAccountsBan,
  adminAccountsCapabilitiesGet,
  adminAccountsCapabilitiesGrant,
  adminAccountsCapabilitiesRevoke,
  adminAccountsCapabilitiesSet,
  adminAccountsCreate,
  adminAccountsList,
  adminAccountsResetInitialPassword,
  adminAccountsUnban,
  adminInviteRegistrationsCreate,
  adminInviteRegistrationsList,
  adminInviteRegistrationsRevoke,
  adminSettingsAuthGet,
  adminSettingsAuthSet,
  auditList,
  capabilitiesList,
  domainsCreate,
  domainsList,
  domainsOptions,
  domainsRelease,
  tokensCreate,
  tokensList,
  tokensRevoke,
  tunnelsCreate,
  tunnelsList,
  tunnelsOptions,
  tunnelsRevoke,
  tunnelsShow,
  turnCredentialsGet,
];
