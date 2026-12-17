-- 0024_dive_device_secret.sql — Dive 设备凭据隔离（change dive-remote-config）
--
-- 归属：FDE2E Dive 远程配置设备隔离（安全红队 P0-1）。
--
-- 背景：账号 token 是账号级凭据；若设备请求只按自报 deviceId 定位设备，
-- 同账号的另一台设备可伪造 deviceId 读取/修改对方的 device 私有档并拿到
-- 明文 API key。本迁移为每个 (account_id, device_id) 绑定独立的设备凭据：
--   * 客户端生成随机 deviceSecret（明文只保存在设备本地）；
--   * register 上报 secret_hash = sha256(deviceSecret)（64 位小写 hex）；
--   * 机器凭据访问 device 范围请求时提交 X-Dive-Device-Secret，服务端
--     sha256 后常量时间比对 secret_hash。
--
-- 零兼容（alpha）：旧设备行 secret_hash 为 NULL，服务端一律拒绝机器请求
-- （返回 404，不泄露存在性），需以新 deviceId 重新注册；不保留绕过路径。
-- 列可空仅用于平滑升级既有数据库行，代码路径不接受 NULL/空值。

-- +goose Up

ALTER TABLE dive_devices
  ADD COLUMN secret_hash text;

ALTER TABLE dive_devices
  ADD CONSTRAINT dive_devices_secret_hash_shape CHECK (
    secret_hash IS NULL OR secret_hash ~ '^[a-f0-9]{64}$'
  );

-- +goose Down

ALTER TABLE dive_devices DROP CONSTRAINT IF EXISTS dive_devices_secret_hash_shape;
ALTER TABLE dive_devices DROP COLUMN IF EXISTS secret_hash;
