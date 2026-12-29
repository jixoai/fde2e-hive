-- 0038_aliyun_ram_generic.sql — 阿里云 RAM 账户去耦合（change refactor-hive-aliyun-ram-generic）
--
-- 阿里云 RAM 账户收敛为通用凭据实体：只保留名称、描述、AccessKeyId/Secret 密文、
-- 状态与最近校验结果，不再持有 region/endpoint。短信通道重新拥有自己的
-- region/endpoint，存量绑定通道从 RAM 账户回填后保留数据。

-- +goose Up

ALTER TABLE sms_channels ADD COLUMN region text NOT NULL DEFAULT 'cn-hangzhou' CHECK (char_length(region) <= 64);
ALTER TABLE sms_channels ADD COLUMN endpoint text NOT NULL DEFAULT '' CHECK (char_length(endpoint) <= 512);
-- 把存量绑定通道的 region/endpoint 从 RAM 账户回填到通道（保留已有配置）
UPDATE sms_channels sc
SET region = a.region, endpoint = a.endpoint
FROM aliyun_ram_accounts a
WHERE a.id = sc.ram_account_id;
UPDATE sms_channels SET endpoint = 'https://dysmsapi.aliyuncs.com/' WHERE endpoint = '';
ALTER TABLE aliyun_ram_accounts DROP COLUMN IF EXISTS region;
ALTER TABLE aliyun_ram_accounts DROP COLUMN IF EXISTS endpoint;

-- +goose Down

ALTER TABLE aliyun_ram_accounts ADD COLUMN region text NOT NULL DEFAULT 'cn-hangzhou';
ALTER TABLE aliyun_ram_accounts ADD COLUMN endpoint text NOT NULL DEFAULT '';
ALTER TABLE sms_channels DROP COLUMN IF EXISTS region;
ALTER TABLE sms_channels DROP COLUMN IF EXISTS endpoint;
