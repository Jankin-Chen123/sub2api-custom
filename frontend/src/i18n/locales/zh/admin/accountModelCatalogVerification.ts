export default {
  title: '模型目录核验',
  description: '核验使用已保存的账号配置。请先保存需要纳入核验的修改。',
  verify: '核验模型目录',
  checking: '核验中',
  requestFailed: '暂时无法完成核验，请稍后重试。',
  states: {
    not_checked: '尚未核验',
    verified: '目录已核对',
    unavailable: '暂未取得目录',
    unsupported: '该账号不支持目录核验',
    stale: '核验结果已过期'
  },
  checkedAt: '上次核验',
  mappings: '已保存的模型映射',
  noMappings: '没有可核对的已保存模型映射。',
  listingHint: '已列出的模型可以尝试调用。目录可能不完整，实际可用性以推理请求为准。',
  requestedModel: '请求模型',
  upstreamModel: '上游模型',
  mappingStatus: {
    listed: '目录已列出',
    not_listed: '目录未列出',
    unverifiable: '无法核对'
  },
  cooldowns: '当前模型冷却',
  noCooldowns: '当前没有模型处于冷却中。',
  cooldownExpiresAt: '冷却至',
  recoveredModels: '本次核验解除的冷却'
}
