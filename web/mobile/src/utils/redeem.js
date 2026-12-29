// 兑换码二维码内容校验：仅接受 32 位十六进制兑换码（忽略首尾空白，大小写不敏感）。
export const normalizeRedeemCode = (raw) => String(raw ?? '').trim().toLowerCase();

export const isRedeemCode = (raw) =>
  /^[0-9a-f]{32}$/.test(normalizeRedeemCode(raw));
