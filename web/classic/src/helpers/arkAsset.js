import { formatPriceWithCeiling } from './priceFormat';
// 素材库（火山方舟素材库）前端共享逻辑：格式白名单校验、状态文案映射。
// 与后端 service/arkassetlib/upload.go 的白名单保持一致。

export const ARK_ASSET_TYPE_EXTS = {
  Image: [
    'jpg',
    'jpeg',
    'png',
    'webp',
    'bmp',
    'tif',
    'tiff',
    'gif',
    'heic',
    'heif',
  ],
  Video: ['mp4', 'mov'],
  Audio: ['wav', 'mp3'],
};

export const ARK_ASSET_LIMITS = {
  Image: {
    maxBytes: 30 * 1024 * 1024,
    minDim: 300,
    maxDim: 6000,
    minRatio: 0.4,
    maxRatio: 2.5,
  },
  Video: { maxBytes: 200 * 1024 * 1024, minDuration: 2, maxDuration: 15 },
  Audio: { maxBytes: 15 * 1024 * 1024, minDuration: 2, maxDuration: 15 },
};

export const ARK_ASSET_MAX_FILES = 10;

export const ARK_SUPPORTED_FORMATS_HINT =
  '图片 jpg/jpeg/png/webp/bmp/tif/tiff/gif/heic/heif，视频 mp4/mov，音频 wav/mp3';

export function assetTypeForExt(ext) {
  const e = String(ext || '')
    .toLowerCase()
    .replace(/^\./, '');
  for (const [type, exts] of Object.entries(ARK_ASSET_TYPE_EXTS)) {
    if (exts.includes(e)) return type;
  }
  return '';
}

export function assetTypeForFileName(name) {
  const idx = String(name || '').lastIndexOf('.');
  if (idx < 0) return '';
  return assetTypeForExt(String(name).slice(idx + 1));
}

export function guessAssetTypeFromUrl(url) {
  let base = String(url || '').toLowerCase();
  const cut = base.search(/[?#]/);
  if (cut >= 0) base = base.slice(0, cut);
  const idx = base.lastIndexOf('.');
  if (idx < 0) return '';
  return assetTypeForExt(base.slice(idx + 1));
}

// validateAssetFileBasic 同步部分：类型与大小。尺寸/时长校验需要读取文件内容，见
// validateAssetFileMedia。返回错误文案（空串 = 通过）。
// limitsMB：服务端 self/status 下发的各类型有效上限（MB，{Image,Video,Audio}）——
// 平台可能调低 MAX_REQUEST_BODY_MB，前端必须与后端同一口径，不传则用火山默认上限。
export function validateAssetFileBasic(name, size, limitsMB) {
  const type = assetTypeForFileName(name);
  if (!type) {
    return {
      type: '',
      error: `不支持的文件类型，${ARK_SUPPORTED_FORMATS_HINT}`,
    };
  }
  const overrideMB = limitsMB && limitsMB[type];
  const limitBytes = overrideMB
    ? overrideMB * 1024 * 1024
    : ARK_ASSET_LIMITS[type].maxBytes;
  if (size > limitBytes) {
    const mb = Math.round(limitBytes / 1024 / 1024);
    return { type, error: `文件过大，当前上限 ${mb}MB` };
  }
  return { type, error: '' };
}

export function typeLabel(type) {
  return { Image: '图片', Video: '视频', Audio: '音频' }[type] || type;
}

// validateImageDimensions 图片边长与宽高比（与后端一致）。
export function validateImageDimensions(width, height) {
  const { minDim, maxDim, minRatio, maxRatio } = ARK_ASSET_LIMITS.Image;
  if (width < minDim || height < minDim || width > maxDim || height > maxDim) {
    return '图片边长需在 300–6000 像素之间';
  }
  const ratio = width / height;
  if (ratio < minRatio || ratio > maxRatio) {
    return '图片宽高比需在 0.4–2.5 之间';
  }
  return '';
}

// validateMediaDuration 音视频时长 2–15s。
export function validateMediaDuration(type, seconds) {
  const { minDuration, maxDuration } = ARK_ASSET_LIMITS[type] || {};
  if (minDuration == null) return '';
  if (!Number.isFinite(seconds) || seconds <= 0) return '';
  if (seconds < minDuration || seconds > maxDuration) {
    return `${typeLabel(type)}时长需在 ${minDuration}–${maxDuration} 秒之间`;
  }
  return '';
}

// validateAssetFileMedia 浏览器端读文件内容做尺寸/时长校验。读不出尺寸/时长时放行
// （heic/tiff 等浏览器解不了，由后端/上游兜底）。
export async function validateAssetFileMedia(file, type) {
  if (type === 'Image') {
    try {
      const url = URL.createObjectURL(file);
      try {
        const img = await new Promise((resolve, reject) => {
          const el = new Image();
          el.onload = () => resolve(el);
          el.onerror = reject;
          el.src = url;
        });
        return validateImageDimensions(img.naturalWidth, img.naturalHeight);
      } finally {
        URL.revokeObjectURL(url);
      }
    } catch {
      return '';
    }
  }
  if (type === 'Video' || type === 'Audio') {
    try {
      const url = URL.createObjectURL(file);
      try {
        const seconds = await new Promise((resolve, reject) => {
          const el = document.createElement(
            type === 'Video' ? 'video' : 'audio',
          );
          el.preload = 'metadata';
          el.onloadedmetadata = () => resolve(el.duration);
          el.onerror = reject;
          el.src = url;
        });
        return validateMediaDuration(type, seconds);
      } finally {
        URL.revokeObjectURL(url);
      }
    } catch {
      return '';
    }
  }
  return '';
}

// ── 状态 → 文案映射（纯函数，便于单测） ─────────────────────────────────────

export const CERT_STATUS_TEXT = {
  0: '未提交',
  1: '审核中',
  2: '已通过',
  3: '已驳回',
};

export function certStatusText(status) {
  return CERT_STATUS_TEXT[status] ?? '未提交';
}

export const ELIGIBILITY_SOURCE_TEXT = {
  kyc: '实名认证',
  enterprise: '企业认证',
  admin_grant: '管理员开放',
  admin_role: '管理员',
  open: '开放',
  none: '无资格',
};

export function eligibilitySourceText(source) {
  return ELIGIBILITY_SOURCE_TEXT[source] ?? '无资格';
}

export function eligibilityBadgeColor(source) {
  switch (source) {
    case 'kyc':
      return 'green';
    case 'enterprise':
      return 'blue';
    case 'admin_grant':
      return 'orange';
    case 'admin_role':
      return 'violet';
    default:
      return 'grey';
  }
}

// usagePercentColor >=80% 黄、100% 红。
export function usageBarColor(used, max) {
  if (!max || max <= 0) return 'green';
  const pct = (used / max) * 100;
  if (pct >= 100) return 'red';
  if (pct >= 80) return 'yellow';
  return 'green';
}

// autoAssetRetentionHint 自动入库素材的存活提示。
export function autoAssetRetentionHint(lastUsedAt, retentionDays, nowTs) {
  const days = Math.floor(
    ((nowTs || Math.floor(Date.now() / 1000)) - (lastUsedAt || 0)) / 86400,
  );
  return `最后使用于 ${days} 天前，超过 ${retentionDays} 天未使用将自动清理`;
}

// priceHint 入库费用提示；单价为 0 返回空串（不显示）。
// 金额格式用项目统一的 formatPriceWithCeiling（与模型广场同口径，不硬编码两位小数）。
export function priceHint(count, unitPrice, groupRatio) {
  if (!unitPrice || unitPrice <= 0) return '';
  const total = count * unitPrice * (groupRatio ?? 1);
  return `本次入库 ${count} 个，预计扣费 ¥${formatPriceWithCeiling(total)}（已含分组倍率），处理失败自动退回`;
}
