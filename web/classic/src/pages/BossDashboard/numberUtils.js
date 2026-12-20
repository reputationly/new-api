// 看板的 Token 量级用中文单位展示。四位数一进，避免在中文界面混用 K/M/B/T。
const formatCompactNumber = (value) => {
  const n = Number(value);
  if (!Number.isFinite(n)) return '0';
  const abs = Math.abs(n);
  if (abs >= 1e12) return `${(n / 1e12).toFixed(2)}万亿`;
  if (abs >= 1e8) return `${(n / 1e8).toFixed(2)}亿`;
  if (abs >= 1e4) return `${(n / 1e4).toFixed(2)}万`;
  return n.toLocaleString('zh-CN');
};

export default formatCompactNumber;
