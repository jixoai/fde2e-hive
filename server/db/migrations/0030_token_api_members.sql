-- 0030_token_api_members.sql — Token API 成员账号直接登录（change feat-token-api-member-login）
--
-- 归属：FDE2E Hive "Token API" 应用服务。在既有授权码底座上增加成员账号主体：
--   * token_api_codes.kind = 'guest' | 'member'；member 行通过 member_account_id
--     指向被启用的企业成员账号；一个成员账号全局只能在一个工作区启用一条记录。
--   * member 行保留内部随机 TK 码（code_hash/code_sealed NOT NULL），但 UI/CLI
--     永不解密展示（reveal 拒绝）；列表/详情/设备/模板/WS 复用同一批表。
--   * token_api_member_tokens：成员设备令牌（hm_ 前缀，库内仅存 sha256，30 天过期）；
--     同一 (access_id, device_id) 重新登录替换旧令牌。
--
-- 边界：不存令牌明文与设备 secret 明文；审计只记元数据。

-- +goose Up

ALTER TABLE token_api_codes
  ADD COLUMN kind text NOT NULL DEFAULT 'guest' CHECK (kind IN ('guest', 'member')),
  ADD COLUMN member_account_id uuid REFERENCES accounts(id) ON DELETE CASCADE,
  ADD CONSTRAINT token_api_codes_kind_member_check
    CHECK ((kind = 'member') = (member_account_id IS NOT NULL));

CREATE UNIQUE INDEX token_api_codes_member_uq
  ON token_api_codes (member_account_id) WHERE kind = 'member';

CREATE TABLE token_api_member_tokens (
  id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  access_id          uuid NOT NULL REFERENCES token_api_codes(id) ON DELETE CASCADE,
  member_account_id  uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  device_id          text NOT NULL CHECK (
    char_length(device_id) BETWEEN 8 AND 128 AND device_id ~ '^[A-Za-z0-9._:-]+$'
  ),
  token_hash         text NOT NULL UNIQUE CHECK (token_hash ~ '^[a-f0-9]{64}$'),
  expires_at         timestamptz NOT NULL,
  created_at         timestamptz NOT NULL DEFAULT now(),
  last_used_at       timestamptz,
  UNIQUE (access_id, device_id)
);

CREATE INDEX token_api_member_tokens_access_idx
  ON token_api_member_tokens (access_id, expires_at);

-- +goose Down

DROP TABLE IF EXISTS token_api_member_tokens;
DROP INDEX IF EXISTS token_api_codes_member_uq;
ALTER TABLE token_api_codes DROP CONSTRAINT IF EXISTS token_api_codes_kind_member_check;
ALTER TABLE token_api_codes DROP COLUMN IF EXISTS member_account_id;
ALTER TABLE token_api_codes DROP COLUMN IF EXISTS kind;
