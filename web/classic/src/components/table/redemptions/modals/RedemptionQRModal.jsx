import React from 'react';
import { Modal, Typography } from '@douyinfe/semi-ui';
import { QRCodeSVG } from 'qrcode.react';
import { useRedemptionQrPolling } from '../../../../hooks/redemptions/useRedemptionQrPolling';

const RedemptionQRModal = ({
  visible,
  record,
  onCancel,
  onStatusChange,
  t,
}) => {
  useRedemptionQrPolling({ visible, record, onStatusChange });

  const key = record?.key || '';

  return (
    <Modal
      title={t('兑换码二维码')}
      visible={visible}
      onCancel={onCancel}
      footer={null}
      width={460}
      centered
    >
      {key ? (
        <div
          style={{
            display: 'flex',
            flexDirection: 'column',
            alignItems: 'center',
            gap: 16,
          }}
        >
          <div
            style={{
              padding: 16,
              background: '#ffffff',
              borderRadius: 8,
              display: 'inline-flex',
            }}
          >
            <QRCodeSVG
              value={key}
              size={256}
              marginSize={4}
              level='M'
              bgColor='#ffffff'
              fgColor='#000000'
              aria-label={t('兑换码二维码')}
            />
          </div>
          <Typography.Text
            style={{
              fontFamily: 'monospace',
              fontSize: 14,
              wordBreak: 'break-all',
              textAlign: 'center',
            }}
          >
            {key}
          </Typography.Text>
        </div>
      ) : null}
    </Modal>
  );
};

export default RedemptionQRModal;
