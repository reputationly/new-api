import { useEffect, useRef } from 'react';
import { API } from '../../helpers';
import { REDEMPTION_STATUS } from '../../constants/redemption.constants';

export const REDEMPTION_QR_POLL_INTERVAL_MS = 2000;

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
 * ignored; a status change or expiry is reported exactly once per open session.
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

    const finish = (change) => {
      if (cancelled || finished) return;
      finished = true;
      onStatusChangeRef.current?.(change);
    };

    const check = async () => {
      if (cancelled || finished || inFlight) return;
      if (typeof document !== 'undefined' && document.hidden) return;

      const current = recordRef.current;
      if (!current || current.id !== redemptionId) return;

      const localChange = evaluateRedemptionChange(current);
      if (localChange) {
        finish(localChange);
        return;
      }

      inFlight = true;
      let res;
      try {
        res = await API.get(`/api/redemption/${redemptionId}`);
      } catch {
        // 临时网络错误不关闭弹窗，等下一轮继续查询
        inFlight = false;
        return;
      }
      inFlight = false;
      if (cancelled || finished) return;

      const body = res?.data;
      if (!body || body.success === false) return;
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
      if (!document.hidden) check();
    };
    document.addEventListener('visibilitychange', handleVisibilityChange);

    return () => {
      cancelled = true;
      if (timer) clearInterval(timer);
      document.removeEventListener('visibilitychange', handleVisibilityChange);
    };
  }, [visible, redemptionId, intervalMs]);
};
