/*
Copyright (C) 2025 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

import React, { useState, useEffect } from 'react';
import { Modal, Button, Typography, Spin } from '@douyinfe/semi-ui';
import { IconDownload } from '@douyinfe/semi-icons';
import { useTranslation } from 'react-i18next';
import { API, showError } from '../../../../helpers';

const { Text } = Typography;

const ContentModal = ({
  isModalOpen,
  setIsModalOpen,
  modalContent,
  isVideo,
  isImage,
  taskId,
  isAdmin,
  prompt = '',
  generationPrompt = '',
}) => {
  const { t } = useTranslation();
  const [videoError, setVideoError] = useState(false);
  const [isLoading, setIsLoading] = useState(false);
  const [downloading, setDownloading] = useState(false);
  // 媒体预览（视频 / 图片）与纯文本预览共用这个弹窗，但尺寸与内容渲染都不同。
  const isMedia = isVideo || isImage;
  // 提示词：普通任务只有一份；聚合模型增强过时，原始提示词与真正下发的提示词不同，
  // 两份都展示。旧任务没有保存提示词，取不到就不显示这一块。
  const promptText = typeof prompt === 'string' ? prompt : '';
  const generationPromptText =
    typeof generationPrompt === 'string' ? generationPrompt : '';
  const promptSections = [];
  if (promptText.trim()) {
    promptSections.push({ label: t('提示词'), text: promptText });
  }
  if (generationPromptText.trim() && generationPromptText !== promptText) {
    promptSections.push({
      label: t('实际生成提示词'),
      text: generationPromptText,
    });
  }

  // 下载：走后端 /download 端点拿「带友好文件名」的签名 URL（带 attachment）。
  // 无 taskId 时如实报错，不再回退成 window.open(原始 URL)——那等于在新标签页里
  // 在线播放，且地址栏里就是一条可转发的直链。
  const handleDownload = async () => {
    if (!taskId) {
      showError(t('无法获取下载链接'));
      return;
    }
    setDownloading(true);
    try {
      // admin 在「全部任务」里看的可能是别人的任务，走 admin 端点（按 task_id 不限 user）。
      const endpoint = isAdmin
        ? `/api/task/${taskId}/download`
        : `/api/task/self/${taskId}/download`;
      const res = await API.get(endpoint);
      if (res.data?.success && res.data?.data?.url) {
        window.location.href = res.data.data.url;
      } else {
        showError(res.data?.message || t('获取下载链接失败'));
      }
    } catch (e) {
      showError(t('下载失败'));
    } finally {
      setDownloading(false);
    }
  };

  useEffect(() => {
    if (isModalOpen && isMedia) {
      setVideoError(false);
      setIsLoading(true);
    }
  }, [isModalOpen, isMedia]);

  const handleVideoError = () => {
    setVideoError(true);
    setIsLoading(false);
  };

  const handleVideoLoaded = () => {
    setIsLoading(false);
  };

  const renderVideoContent = () => {
    if (videoError) {
      return (
        <div style={{ textAlign: 'center', padding: '40px' }}>
          <Text
            type='tertiary'
            style={{ display: 'block', marginBottom: '16px' }}
          >
            {t('视频无法在当前浏览器中播放，这可能是由于：')}
          </Text>
          <Text
            type='tertiary'
            style={{ display: 'block', marginBottom: '8px', fontSize: '12px' }}
          >
            {t('• 视频服务商的跨域限制')}
          </Text>
          <Text
            type='tertiary'
            style={{ display: 'block', marginBottom: '8px', fontSize: '12px' }}
          >
            {t('• 需要特定的请求头或认证')}
          </Text>
          <Text
            type='tertiary'
            style={{ display: 'block', marginBottom: '16px', fontSize: '12px' }}
          >
            {t('• 防盗链保护机制')}
          </Text>

          {/* 只留「下载」：原先的「在新标签页中打开」「复制链接」以及下面那块原样
              摊出来的 URL，交出去的都是 7 天有效的签名直链，粘到站外任何地方都能
              在线播放。内容审核尚不完善，在线浏览只保留在站内，站外一律走下载。 */}
          <div style={{ marginTop: '20px' }}>
            <Button
              icon={<IconDownload />}
              loading={downloading}
              onClick={handleDownload}
            >
              {t('下载')}
            </Button>
          </div>
        </div>
      );
    }

    return (
      <div style={{ position: 'relative', height: '100%' }}>
        <Button
          icon={<IconDownload />}
          loading={downloading}
          onClick={handleDownload}
          size='small'
          style={{ position: 'absolute', top: 8, right: 8, zIndex: 11 }}
        >
          {t('下载')}
        </Button>
        {isLoading && (
          <div
            style={{
              position: 'absolute',
              top: '50%',
              left: '50%',
              transform: 'translate(-50%, -50%)',
              zIndex: 10,
            }}
          >
            <Spin size='large' />
          </div>
        )}
        <video
          src={modalContent}
          controls
          style={{
            width: '100%',
            height: '100%',
            maxWidth: '100%',
            maxHeight: '100%',
            objectFit: 'contain',
          }}
          onError={handleVideoError}
          onLoadedData={handleVideoLoaded}
          onLoadStart={() => setIsLoading(true)}
        />
      </div>
    );
  };

  // 图片预览。与视频共用「右上角下载 + 居中 Spin」的骨架，但失败时不套用视频那段
  // 「跨域/防盗链」文案——图片加载失败的成因不同（多半是签名 URL 过期），照搬会误导。
  const renderImageContent = () => {
    if (videoError) {
      return (
        <div style={{ textAlign: 'center', padding: '40px' }}>
          <Text
            type='tertiary'
            style={{ display: 'block', marginBottom: '16px' }}
          >
            {t('图片加载失败，签名链接可能已过期，请重新打开本页面重试')}
          </Text>
          <Button
            icon={<IconDownload />}
            loading={downloading}
            onClick={handleDownload}
          >
            {t('下载')}
          </Button>
        </div>
      );
    }

    return (
      <div style={{ position: 'relative', height: '100%' }}>
        <Button
          icon={<IconDownload />}
          loading={downloading}
          onClick={handleDownload}
          size='small'
          style={{ position: 'absolute', top: 8, right: 8, zIndex: 11 }}
        >
          {t('下载')}
        </Button>
        {isLoading && (
          <div
            style={{
              position: 'absolute',
              top: '50%',
              left: '50%',
              transform: 'translate(-50%, -50%)',
              zIndex: 10,
            }}
          >
            <Spin size='large' />
          </div>
        )}
        <img
          src={modalContent}
          alt={t('生成结果')}
          style={{
            width: '100%',
            height: '100%',
            objectFit: 'contain',
          }}
          onError={handleVideoError}
          onLoad={handleVideoLoaded}
        />
      </div>
    );
  };

  return (
    <Modal
      visible={isModalOpen}
      onOk={() => setIsModalOpen(false)}
      onCancel={() => setIsModalOpen(false)}
      closable={null}
      bodyStyle={
        isMedia
          ? { padding: 0, overflow: 'hidden' }
          : {
              height: '400px',
              maxHeight: '80vh',
              overflow: 'auto',
              padding: '24px',
            }
      }
      width={isMedia ? '90vw' : 800}
      style={isMedia ? { maxWidth: 960 } : undefined}
    >
      {isMedia ? (
        <div
          style={{
            display: 'flex',
            flexDirection: 'column',
            height: '70vh',
            maxHeight: '80vh',
          }}
        >
          <div style={{ flex: 1, minHeight: 0, overflow: 'auto' }}>
            {isVideo && renderVideoContent()}
            {isImage && renderImageContent()}
          </div>
          {promptSections.length > 0 && (
            <div
              style={{
                flexShrink: 0,
                maxHeight: '28vh',
                overflowY: 'auto',
                borderTop: '1px solid var(--semi-color-border)',
                padding: '12px 24px',
              }}
            >
              {promptSections.map((section, index) => (
                <div
                  key={`${section.label}-${index}`}
                  style={{ marginTop: index === 0 ? 0 : 12 }}
                >
                  <Text
                    type='tertiary'
                    size='small'
                    strong
                    style={{ display: 'block', marginBottom: 4 }}
                  >
                    {section.label}
                  </Text>
                  <Text
                    style={{
                      display: 'block',
                      whiteSpace: 'pre-wrap',
                      wordBreak: 'break-word',
                    }}
                  >
                    {section.text}
                  </Text>
                </div>
              ))}
            </div>
          )}
        </div>
      ) : (
        <p style={{ whiteSpace: 'pre-line' }}>{modalContent}</p>
      )}
    </Modal>
  );
};

export default ContentModal;
