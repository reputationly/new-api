// 分辨率约束按设备主方向（横屏）计算，竖屏时浏览器会自动把画面转成 720×1280。
// 不要按屏幕方向交换宽高：那样会先从横向画面里裁出一条再旋转，视野反而更窄。
export const SCANNER_VIDEO_CONSTRAINTS = {
  facingMode: { ideal: 'environment' },
  width: { ideal: 1280 },
  height: { ideal: 720 },
};

const getFocusModes = (capabilities) =>
  Array.isArray(capabilities?.focusMode) ? capabilities.focusMode : [];

// 扫码期间要一直保持的相机设置：连续对焦，以及把被放大的变焦退回 1 倍
// （最小值大于 1 的设备退到最小值）。只包含设备明确支持的项，都不支持时为空对象。
export const buildCameraSettings = (capabilities, settings) => {
  const result = {};
  if (getFocusModes(capabilities).includes('continuous')) {
    result.focusMode = 'continuous';
  }
  const { min, max } = capabilities?.zoom || {};
  if (Number.isFinite(min) && Number.isFinite(max)) {
    const target = Math.max(1, min);
    if (settings?.zoom > target && target <= max) result.zoom = target;
  }
  return result;
};

// 点击对焦要追加的设置。优先 single-shot；只有 continuous 时靠兴趣点引导重新对焦。
// 两者都不行就返回 null，界面不提示一个不会生效的操作。
export const buildTapFocus = (capabilities, pointsOfInterestSupported) => {
  const focusModes = getFocusModes(capabilities);
  // 点击任意位置都按画面中心对焦，不做点击坐标到视频坐标的映射。
  const center = pointsOfInterestSupported
    ? { pointsOfInterest: [{ x: 0.5, y: 0.5 }] }
    : {};
  if (focusModes.includes('single-shot')) {
    return { focusMode: 'single-shot', ...center };
  }
  if (focusModes.includes('continuous') && pointsOfInterestSupported) {
    return { focusMode: 'continuous', ...center };
  }
  return null;
};

// applyConstraints 会替换之前的全部约束，所以每次都要带上分辨率和完整的相机设置。
// 部分旧版 Chromium 不允许两类约束混用，被拒绝时只提交相机设置。
export const applyCameraSettings = async (controls, cameraSettings) => {
  const advanced = [cameraSettings];
  const allTracks = () => true;
  try {
    await controls.streamVideoConstraintsApply(
      { ...SCANNER_VIDEO_CONSTRAINTS, advanced },
      allTracks,
    );
  } catch {
    await controls.streamVideoConstraintsApply({ advanced }, allTracks);
  }
};
