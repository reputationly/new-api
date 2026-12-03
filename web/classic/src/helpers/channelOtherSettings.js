export function parseChannelOtherSettings(settingsJson) {
  if (!settingsJson) return {};
  try {
    const parsed = JSON.parse(settingsJson);
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? parsed : {};
  } catch (error) {
    console.error('解析设置失败:', error);
    return {};
  }
}

export function writeChannelOtherSetting(settingsJson, key, value) {
  return JSON.stringify({ ...parseChannelOtherSettings(settingsJson), [key]: value });
}
