import React, { useCallback, useEffect, useRef, useState } from 'react';
import { BrowserQRCodeReader } from '@zxing/browser';
import { CloseOutline, ScanCodeOutline } from 'antd-mobile-icons';

import { isRedeemCode, normalizeRedeemCode } from '../utils/redeem';
import {
  buildCameraTuningConstraints,
  buildScannerConstraints,
  buildTapFocusConstraint,
  canTapToFocus,
  shouldRequestContinuousFocus,
} from '../utils/scannerCamera';

const INVALID_QR_HINT = '未识别到有效兑换码，请重试或手动输入';

function getCameraErrorMessage(err) {
  switch (err?.name) {
    case 'NotAllowedError':
    case 'PermissionDeniedError':
    case 'SecurityError':
      return '相机权限未开启，请在浏览器设置中允许访问相机，或手动输入兑换码';
    case 'NotFoundError':
    case 'DevicesNotFoundError':
      return '未检测到可用相机，请手动输入兑换码';
    case 'NotReadableError':
    case 'TrackStartError':
      return '相机被其他应用占用或无法启动，请手动输入兑换码';
    default:
      return '无法启动相机，请手动输入兑换码';
  }
}

const tuneCameraControls = async (controls) => {
  // ZXing 的 trackFilter 参数在两个方法里分别走 find / filter，使用同一谓词即可。
  const matchVideoTrack = () => true;
  let capabilities = {};
  let settings = {};
  try {
    capabilities = controls.streamVideoCapabilitiesGet?.(matchVideoTrack) || {};
  } catch {
    // 浏览器不实现 getCapabilities 时继续尝试，applyConstraints 失败会被吞掉。
  }
  try {
    settings = controls.streamVideoSettingsGet?.(matchVideoTrack) || {};
  } catch {
    // 拿不到当前设置时只尝试对焦，不动 zoom。
  }

  if (!controls?.streamVideoConstraintsApply) {
    return { capabilities, settings };
  }

  for (const constraint of buildCameraTuningConstraints(
    capabilities,
    settings,
  )) {
    try {
      await controls.streamVideoConstraintsApply(
        { advanced: [constraint] },
        matchVideoTrack,
      );
    } catch {
      // 个别机型不支持某条约束时忽略，不能影响扫码主流程。
    }
  }
  return { capabilities, settings };
};

const getFocusSupportOptions = () => {
  try {
    const supported = navigator.mediaDevices?.getSupportedConstraints?.() || {};
    return {
      pointsOfInterestSupported: Boolean(supported.pointsOfInterest),
    };
  } catch {
    return { pointsOfInterestSupported: false };
  }
};

// 全屏二维码扫描层：只识别二维码，识别到有效兑换码后立刻停止相机并交给页面回填，
// 不在扫描层内做任何提交。关闭 / 卸载时统一释放摄像头。
const QrScannerOverlay = ({ onClose, onDetected }) => {
  const videoRef = useRef(null);
  const controlsRef = useRef(null);
  const activeRef = useRef(true);
  const lastInvalidRef = useRef({ text: '', at: 0 });
  const cameraCapabilitiesRef = useRef({});
  const cameraFocusOptionsRef = useRef({});
  const focusCueTimerRef = useRef(null);
  const focusResumeTimerRef = useRef(null);
  const [error, setError] = useState('');
  const [hint, setHint] = useState('');
  const [canTapFocus, setCanTapFocus] = useState(false);
  const [focusCue, setFocusCue] = useState(null);

  const stopCamera = useCallback((controls) => {
    activeRef.current = false;
    const target = controls || controlsRef.current;
    controlsRef.current = null;
    if (!target) return;
    try {
      target.stop();
    } catch (e) {
      // 释放失败不影响返回手动输入
    }
  }, []);

  useEffect(() => {
    activeRef.current = true;

    if (!navigator.mediaDevices?.getUserMedia) {
      setError('当前浏览器不支持相机扫码，请手动输入兑换码');
      return undefined;
    }

    let cancelled = false;
    setCanTapFocus(false);
    setFocusCue(null);
    cameraCapabilitiesRef.current = {};
    cameraFocusOptionsRef.current = {};
    const reader = new BrowserQRCodeReader(undefined, {
      delayBetweenScanAttempts: 250,
      delayBetweenScanSuccess: 500,
    });

    reader
      .decodeFromConstraints(
        buildScannerConstraints(window.innerWidth, window.innerHeight),
        videoRef.current,
        (result, _error, controls) => {
          if (cancelled || !activeRef.current || !result) return;
          const text = result.getText();
          if (isRedeemCode(text)) {
            stopCamera(controls);
            onDetected(normalizeRedeemCode(text));
            return;
          }
          const now = Date.now();
          const last = lastInvalidRef.current;
          if (last.text === text && now - last.at < 2000) return;
          lastInvalidRef.current = { text, at: now };
          setHint(INVALID_QR_HINT);
        },
      )
      .then((controls) => {
        if (cancelled || !activeRef.current) {
          try {
            controls?.stop();
          } catch (e) {
            // 相机初始化晚于页面关闭时补一次释放
          }
          return;
        }
        controlsRef.current = controls;
        const focusOptions = getFocusSupportOptions();
        cameraFocusOptionsRef.current = focusOptions;
        void tuneCameraControls(controls)
          .then(({ capabilities }) => {
            if (
              cancelled ||
              !activeRef.current ||
              controlsRef.current !== controls
            ) {
              return;
            }
            cameraCapabilitiesRef.current = capabilities || {};
            setCanTapFocus(canTapToFocus(capabilities || {}, focusOptions));
          })
          .catch(() => {});
      })
      .catch((err) => {
        if (cancelled || !activeRef.current) return;
        console.error('二维码扫描启动失败', err);
        setError(getCameraErrorMessage(err));
      });

    return () => {
      cancelled = true;
      clearTimeout(focusCueTimerRef.current);
      clearTimeout(focusResumeTimerRef.current);
      stopCamera();
    };
  }, [onDetected, stopCamera]);

  const handleClose = () => {
    stopCamera();
    onClose();
  };

  const handleFocusTap = async (event) => {
    if (!canTapFocus) return;
    if (event.target?.closest?.('button, a, input')) return;

    const video = videoRef.current;
    const controls = controlsRef.current;
    if (!video || !controls?.streamVideoConstraintsApply) return;

    const capabilities = cameraCapabilitiesRef.current;
    const options = cameraFocusOptionsRef.current;
    const constraint = buildTapFocusConstraint(capabilities, options);
    if (!constraint) return;

    setFocusCue(Date.now());
    clearTimeout(focusCueTimerRef.current);
    focusCueTimerRef.current = setTimeout(() => setFocusCue(null), 900);

    clearTimeout(focusResumeTimerRef.current);
    try {
      await controls.streamVideoConstraintsApply(constraint, () => true);
    } catch {
      // 浏览器拒绝本次对焦约束时保持原状态，继续扫码。
    }

    const usesSingleShot = constraint.advanced.some(
      (item) => item.focusMode === 'single-shot',
    );
    if (usesSingleShot && shouldRequestContinuousFocus(capabilities)) {
      focusResumeTimerRef.current = setTimeout(() => {
        if (!activeRef.current || controlsRef.current !== controls) return;
        void Promise.resolve(
          controls.streamVideoConstraintsApply(
            { advanced: [{ focusMode: 'continuous' }] },
            () => true,
          ),
        ).catch(() => {});
      }, 2500);
    }
  };

  return (
    <div
      className='m-scan-overlay'
      role='dialog'
      aria-modal='true'
      aria-label='扫码识别兑换码'
    >
      <div className='m-scan-top'>
        <button
          type='button'
          className='m-scan-close'
          aria-label='关闭扫码'
          onClick={handleClose}
        >
          <CloseOutline />
        </button>
        <div className='m-scan-title'>扫码识别兑换码</div>
        <div className='m-scan-top-spacer' />
      </div>

      {error ? (
        <div className='m-scan-error'>
          <div className='m-scan-error-icon'>
            <ScanCodeOutline />
          </div>
          <div className='m-scan-error-text'>{error}</div>
          <button
            type='button'
            className='m-scan-manual-btn'
            onClick={handleClose}
          >
            手动输入兑换码
          </button>
        </div>
      ) : (
        <>
          <video
            ref={videoRef}
            className='m-scan-video'
            playsInline
            muted
            autoPlay
          />
          <div className='m-scan-mask' onClick={handleFocusTap}>
            <div className='m-scan-frame'>
              <span className='m-scan-line' />
            </div>
            <div className='m-scan-instruction'>
              将兑换码二维码放入框内，即可自动识别
            </div>
            {canTapFocus && (
              <div className='m-scan-focus-tip'>轻点画面可手动对焦</div>
            )}
            {hint && <div className='m-scan-hint'>{hint}</div>}
            <button
              type='button'
              className='m-scan-manual-btn'
              onClick={handleClose}
            >
              手动输入兑换码
            </button>
          </div>
          {focusCue && <span key={focusCue} className='m-scan-focus-cue' />}
        </>
      )}
    </div>
  );
};

export default QrScannerOverlay;
