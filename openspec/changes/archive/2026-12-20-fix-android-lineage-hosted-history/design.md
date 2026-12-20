## 设计

- `installAndroidSigningLineage` 对 lineage 链中除新证书外的历史指纹，用 `signingKeyAvailableToDevice` 判断可用性（同 provider 或 `hive_encrypted`），不再只接受 `provider_id == 当前设备`。
- 历史项不再以 `ValidUntil.After(now)` 拒绝；仍拒绝已撤销、缺少有效期元数据、重复登记或类型/分组/指纹不匹配的 key。
- 历史项本地校验改调 `verifyLocalSigningKeyWithExpiredHistory(..., true)`；它仍校验指纹、有效期元数据一致、类型、账号/分组与托管字段。
- 待轮换的新目标 key 保持 `verifyLocalSigningKey`（不允许过期）；现有旧活动 key 与 lineage 根在轮换前置步骤中也已使用允许过期的验证路径。
