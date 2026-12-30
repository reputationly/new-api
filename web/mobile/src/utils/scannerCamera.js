const SCAN_SHORT_EDGE = 720;
const SCAN_LONG_EDGE = 1280;

// 竖屏设备优先请求竖屏流，避免微信/移动浏览器返回横屏画面后再被铺满裁切，
// 看起来像镜头被放大。横竖屏使用同一对 720p 边长，扫码清晰度保持不变。
export const buildScannerConstraints = (viewportWidth, viewportHeight) => {
  const portrait = viewportHeight >= viewportWidth;
  return {
    audio: false,
    video: {
      facingMode: { ideal: 'environment' },
      width: { ideal: portrait ? SCAN_SHORT_EDGE : SCAN_LONG_EDGE },
      height: { ideal: portrait ? SCAN_LONG_EDGE : SCAN_SHORT_EDGE },
    },
  };
};

const normalizeEnum = (value) => {
  if (Array.isArray(value)) return value;
  if (typeof value === 'string' && value) return [value];
  return [];
};

export const getFocusModes = (capabilities = {}) =>
  normalizeEnum(capabilities?.focusMode);

export const shouldRequestContinuousFocus = (capabilities = {}) => {
  const focusModes = getFocusModes(capabilities);
  return focusModes.length === 0 || focusModes.includes('continuous');
};

const normalizeZoomRange = (value) => {
  if (typeof value === 'number' && Number.isFinite(value)) {
    return { min: value, max: value };
  }
  if (Array.isArray(value)) {
    const numbers = value.filter(
      (item) => typeof item === 'number' && Number.isFinite(item),
    );
    if (numbers.length > 0) {
      return { min: Math.min(...numbers), max: Math.max(...numbers) };
    }
    return null;
  }
  if (value && typeof value === 'object') {
    const { min, max } = value;
    if (Number.isFinite(min) && Number.isFinite(max)) {
      return { min, max };
    }
  }
  return null;
};

// 相机能力因浏览器而异；只下发已知支持或无法判定时可能被忽略的约束，
// 由调用方逐条 apply，失败时继续扫码不阻断主流程。
export const buildCameraTuningConstraints = (
  capabilities = {},
  settings = {},
) => {
  const advanced = [];

  if (shouldRequestContinuousFocus(capabilities)) {
    advanced.push({ focusMode: 'continuous' });
  }

  const currentZoom =
    typeof settings?.zoom === 'number' && Number.isFinite(settings.zoom)
      ? settings.zoom
      : null;
  if (currentZoom !== null && currentZoom > 1) {
    const zoomRange = normalizeZoomRange(capabilities?.zoom);
    if (zoomRange) {
      if (zoomRange.min <= 1 && 1 <= zoomRange.max) {
        advanced.push({ zoom: 1 });
      } else if (zoomRange.min > 1 && currentZoom > zoomRange.min) {
        // 有些设备的最小值本身就大于 1；退到最广端，避免继续放大。
        advanced.push({ zoom: zoomRange.min });
      }
    } else {
      // 部分 iOS Safari 版本不报告 zoom 能力，但仍接受 applyConstraints。
      advanced.push({ zoom: 1 });
    }
  }

  return advanced;
};

// 手动点击对焦约束。优先 single-shot；设备只暴露 continuous 时用兴趣点引导
// 连续对焦，否则宁可返回 null，不在界面上承诺一个实际不会生效的交互。
export const buildTapFocusConstraint = (capabilities = {}, options = {}) => {
  const focusModes = getFocusModes(capabilities);
  const { pointsOfInterestSupported = false } = options;
  let focusMode = null;

  if (focusModes.includes('single-shot')) {
    focusMode = 'single-shot';
  } else if (focusModes.includes('continuous') && pointsOfInterestSupported) {
    focusMode = 'continuous';
  }

  if (!focusMode) return null;

  const constraint = { focusMode };
  if (pointsOfInterestSupported) {
    // 点击任意位置都按画面中心对焦，不做点击坐标到视频坐标的映射。
    constraint.pointsOfInterest = [{ x: 0.5, y: 0.5 }];
  }
  return { advanced: [constraint] };
};

export const canTapToFocus = (capabilities = {}, options = {}) =>
  Boolean(buildTapFocusConstraint(capabilities, options));
