// 某个模型在某个分组下能不能用积分抵扣。
//
// **与 calculateModelPrice 里算积分价那段是同一套规则**（全局开关 + 单位积分额度
// > 0 + 模型在渠道白名单里 + 该模型用的分组在积分分组里）。抽成不依赖 UI 的纯函数，
// 让 PC / 手机端模型广场共用，避免两端口径漂移。
//
// selectedGroup 传具体分组时，那个分组必须**同时**在模型可用分组与积分分组里；传
// 'all'/空则只要有一个可用分组命中即可。白名单为 null = 后端没启用渠道白名单那一层，
// 退回只看分组的旧口径。
export const isPointsEligible = (
  model,
  { pointsConfig, selectedGroup } = {},
) => {
  if (!pointsConfig?.enabled || !(pointsConfig?.quotaPerPoint > 0)) {
    return false;
  }
  const whitelist = pointsConfig.enabledModels;
  if (Array.isArray(whitelist) && !whitelist.includes(model?.model_name)) {
    return false;
  }
  const groups = Array.isArray(model?.enable_groups) ? model.enable_groups : [];
  const pointGroups = pointsConfig.enabledGroups || [];
  if (selectedGroup && selectedGroup !== 'all') {
    return (
      pointGroups.includes(selectedGroup) && groups.includes(selectedGroup)
    );
  }
  return groups.some((g) => pointGroups.includes(g));
};
