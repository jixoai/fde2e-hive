-- 0039_domain_dns.sql — 域名管理（AliDNS）通道（change feat-hive-domain-dns）
--
-- 域名通道绑定通用阿里云 RAM 账户，保存自己的 endpoint/状态/优先级；域名与
-- 解析记录实时读写 AliDNS，不落库。

-- +goose Up

CREATE TABLE domain_channels (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  name text NOT NULL UNIQUE CHECK (char_length(name) BETWEEN 1 AND 64),
  provider text NOT NULL DEFAULT 'aliyun' CHECK (provider IN ('aliyun')),
  ram_account_id uuid NOT NULL REFERENCES aliyun_ram_accounts(id) ON DELETE RESTRICT,
  endpoint text NOT NULL DEFAULT '' CHECK (char_length(endpoint) <= 512),
  status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','disabled')),
  priority integer NOT NULL DEFAULT 100 CHECK (priority BETWEEN 0 AND 10000),
  last_checked_at timestamptz,
  last_check_ok boolean,
  created_by uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX domain_channels_status_idx ON domain_channels (status);
CREATE INDEX domain_channels_ram_idx ON domain_channels (ram_account_id);

-- +goose Down

DROP TABLE IF EXISTS domain_channels;
