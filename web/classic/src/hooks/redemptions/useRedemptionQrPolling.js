import { useEffect, useRef } from 'react';
import { API } from '../../helpers';
import { REDEMPTION_STATUS } from '../../constants/redemption.constants';

export const REDEMPTION_QR_POLL_INTERVAL_MS = 2000;
// 典型流程是管理员刚打开二维码、用户立刻扫码，前 30 秒保持 2 秒查询；长时间
// 开着弹窗后降到 10 秒一次，避免一个弹窗在 180 秒内消耗掉一半的全局 API 限流
// 额度（默认 180 次/180 秒/IP）。任何请求失败都不弹全局错误提示。
export const REDEMPTION_QR_FAST_POLL_WINDOW_MS = 30000;
export const REDEMPTION_QR_IDLE_POLL_INTERVAL_MS = 10000;

const RECORD_NOT_FOUND_PATTERN = /record not found/i;

export const isRedemptionExpired = (record, nowMs = Date.now()) => {
  if (!record) return false;
  const expiredTime = Number(record.expired_time);
  return (
    record.status === REDEMPTION_STATUS.UNUSED &&
    Number.isFinite(expiredTime) &&
    expiredTime > 0 &&
    expiredTime < Math.floor(nowMs / 1000)
  );
};

export const canShowRedemptionQr = (record, nowMs = Date.now()) => {
  return (
    !!record &&
    record.status === REDEMPTION_STATUS.UNUSED &&
    !isRedemptionExpired(record, nowMs)
  );
};

const evaluateRedemptionChange = (record, nowMs = Date.now()) => {
  if (!record) return null;
  if (record.status !== REDEMPTION_STATUS.UNUSED) {
    return { status: record.status, expired: false };
  }
  if (isRedemptionExpired(record, nowMs)) {
    return { status: record.status, expired: true };
  }
  return null;
};

/**
 * Poll one redemption while its QR modal is open. Transient request failures are
 * ignored; a status change, expiry or deletion is reported once per open session.
 */
export const useRedemptionQrPolling = ({
  visible,
  record,
  onStatusChange,
  intervalMs = REDEMPTION_QR_POLL_INTERVAL_MS,
}) => {
  const onStatusChangeRef = useRef(onStatusChange);
  onStatusChangeRef.current = onStatusChange;
  const recordRef = useRef(record);
  recordRef.current = record;

  const redemptionId = record?.id;

  useEffect(() => {
    if (!visible || redemptionId == null) return undefined;

    let cancelled = false;
    let finished = false;
    let inFlight = false;
    let timer = null;
    const startedAt = Date.now();
    let lastRequestAt = 0;

    const finish = (change) => {
      if (cancelled || finished) return;
      finished = true;
      onStatusChangeRef.current?.(change);
    };

    const check = async (force = false) => {
      if (cancelled || finished || inFlight) return;
      if (typeof document !== 'undefined' && document.hidden) return;

      const current = recordRef.current;
      if (!current || current.id !== redemptionId) return;

      const localChange = evaluateRedemptionChange(current);
      if (localChange) {
        finish(localChange);
        return;
      }

      const now = Date.now();
      const inFastWindow = now - startedAt < REDEMPTION_QR_FAST_POLL_WINDOW_MS;
      if (
        !force &&
        !inFastWindow &&
        now - lastRequestAt < REDEMPTION_QR_IDLE_POLL_INTERVAL_MS
      ) {
        return;
      }

      inFlight = true;
      lastRequestAt = now;
      let res;
      try {
        res = await API.get(`/api/redemption/${redemptionId}`, {
          skipErrorHandler: true,
        });
      } catch (error) {
        // 临时网络错误不关闭弹窗，等下一轮继续查询
        inFlight = false;
        if (cancelled || finished) return;
        if (error?.response?.status === 404) {
          finish({ status: null, removed: true });
        }
        return;
      }
      inFlight = false;
      if (cancelled || finished) return;

      const body = res?.data;
      if (!body) return;
      if (body.success === false) {
        // GET /api/redemption/:id 对不存在的记录返回 HTTP 200 + success=false，
        // message 为 GORM 的 "record not found"；此时弹窗必须关闭并刷新列表。
        if (RECORD_NOT_FOUND_PATTERN.test(String(body.message || ''))) {
          finish({ status: null, removed: true });
        }
        return;
      }
      const latest = body.data;
      if (!latest || typeof latest !== 'object') return;

      const change = evaluateRedemptionChange({
        ...current,
        status: latest.status ?? current.status,
        expired_time: latest.expired_time ?? current.expired_time,
      });
      if (change) finish(change);
    };

    const tick = () => {
      if (!cancelled && !finished) check();
    };

    check();
    timer = setInterval(tick, intervalMs);

    const handleVisibilityChange = () => {
      if (!document.hidden) check(true);
    };
    document.addEventListener('visibilitychange', handleVisibilityChange);

    return () => {
      cancelled = true;
      if (timer) clearInterval(timer);
      document.removeEventListener('visibilitychange', handleVisibilityChange);
    };
  }, [visible, redemptionId, intervalMs]);
};
