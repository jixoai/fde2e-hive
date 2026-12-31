-- 0058_account_attributes.sql — 通用账号属性表（account_attributes）
--
-- 归属：change account-attributes（Owner 2026-12-31 裁决：交易密码 verifier 从 chat 客户端
-- 迁到服务端通用账号属性）。
--
--   * 表 account_attributes：每个账号一组 key/value 属性（主键 account_id + key），
--     账号删除级联删除。首个属性 key=trade_password，value 为客户端计算的 PBKDF2
--     verifier（绝不存明文/KEK）；写入端用服务端 allowlist 限 key，本迁移只约束
--     通用形状：key 格式 ^[a-z][a-z0-9_.-]{0,63}$，value 序列化大小 ≤4096 字节。
--   * 不建额外索引：查询总是按 (account_id, key) 或 account_id 全量（PK 前缀足够）。
--   * Down 直接删表；属性历史不保留（零兼容）。

-- +goose Up

CREATE TABLE account_attributes (
  account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  key        text NOT NULL,
  value      jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (account_id, key),
  CONSTRAINT account_attributes_key_check CHECK (
    char_length(key) <= 64
    AND key ~ '^[a-z][a-z0-9_.-]{0,63}$'
  ),
  CONSTRAINT account_attributes_value_size_check CHECK (
    octet_length(value::text) <= 4096
  )
);

-- +goose Down

DROP TABLE IF EXISTS account_attributes;
