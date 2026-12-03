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

import i18next from 'i18next';
import { Modal, Tag, Typography, Avatar } from '@douyinfe/semi-ui';
import { copy, showSuccess } from './utils';
import {
  getDisplayCurrency,
  getQuotaPerYuan,
  getQuotaPerUnit,
  getUsdExchangeRate,
  LEGACY_LOG_SOURCE_RATE,
  getRecordedLogRate,
} from './quota';
import { stripExprVersion } from './exprVersion';
import { exprUsesFX, parseTiersFromExpr } from './billingExprTerms';
import { arkBillingTierLabel } from './arkBilling';
import { getExprPriceScale } from './exprPrice';
import { MOBILE_BREAKPOINT } from '../hooks/common/useIsMobile';
import { BILLING_PRICING_VARS, BILLING_VAR_REGEX } from '../constants';
import { visit } from 'unist-util-visit';
import * as LobeIcons from '@lobehub/icons';
import {
  OpenAI,
  Claude,
  Gemini,
  Moonshot,
  Zhipu,
  Qwen,
  DeepSeek,
  Minimax,
  Wenxin,
  Spark,
  Midjourney,
  Hunyuan,
  Cohere,
  Cloudflare,
  Ai360,
  Yi,
  Jina,
  Mistral,
  XAI,
  Ollama,
  Doubao,
  Suno,
  Xinference,
  OpenRouter,
  Dify,
  Coze,
  SiliconCloud,
  FastGPT,
  Kling,
  Jimeng,
  Perplexity,
  Replicate,
} from '@lobehub/icons';

import {
  LayoutDashboard,
  TerminalSquare,
  MessageSquare,
  Key,
  BarChart3,
  Image as ImageIcon,
  CheckSquare,
  CreditCard,
  Layers,
  Gift,
  User,
  Settings,
  CircleUser,
  Package,
  Server,
  CalendarClock,
  BookOpenCheck,
  IdCard,
  Building2,
  Ticket,
  Users,
  Video,
  Music,
  AudioWaveform,
  UsersRound,
  FlaskConical,
  Landmark,
  ShieldAlert,
  PackagePlus,
} from 'lucide-react';
import {
  SiAtlassian,
  SiAuth0,
  SiAuthentik,
  SiBitbucket,
  SiDiscord,
  SiDropbox,
  SiFacebook,
  SiGitea,
  SiGithub,
  SiGitlab,
  SiGoogle,
  SiKeycloak,
  SiLinkedin,
  SiNextcloud,
  SiNotion,
  SiOkta,
  SiOpenid,
  SiReddit,
  SiSlack,
  SiTelegram,
  SiTwitch,
  SiWechat,
  SiX,
} from 'react-icons/si';

// 获取侧边栏Lucide图标组件
export function getLucideIcon(key, selected = false) {
  const size = 16;
  const strokeWidth = 2;
  const SELECTED_COLOR = 'var(--semi-color-primary)';
  const iconColor = selected ? SELECTED_COLOR : 'currentColor';
  const commonProps = {
    size,
    strokeWidth,
    className: `transition-colors duration-200 ${selected ? 'transition-transform duration-200 scale-105' : ''}`,
  };

  // 根据不同的key返回不同的图标
  switch (key) {
    case 'detail':
      return <LayoutDashboard {...commonProps} color={iconColor} />;
    case 'playground':
      return <TerminalSquare {...commonProps} color={iconColor} />;
    case 'video':
      return <Video {...commonProps} color={iconColor} />;
    case 'music':
      return <Music {...commonProps} color={iconColor} />;
    case 'audio':
      return <AudioWaveform {...commonProps} color={iconColor} />;
    case 'image':
      return <ImageIcon {...commonProps} color={iconColor} />;
    case 'chat':
      return <MessageSquare {...commonProps} color={iconColor} />;
    case 'token':
      return <Key {...commonProps} color={iconColor} />;
    case 'log':
      return <BarChart3 {...commonProps} color={iconColor} />;
    case 'midjourney':
      return <ImageIcon {...commonProps} color={iconColor} />;
    case 'task':
      return <CheckSquare {...commonProps} color={iconColor} />;
    case 'topup':
      return <CreditCard {...commonProps} color={iconColor} />;
    case 'channel':
      return <Layers {...commonProps} color={iconColor} />;
    case 'redemption':
      return <Gift {...commonProps} color={iconColor} />;
    case 'user':
    case 'personal':
      return <User {...commonProps} color={iconColor} />;
    case 'modelPricing':
    case 'models':
      return <Package {...commonProps} color={iconColor} />;
    case 'deployment':
      return <Server {...commonProps} color={iconColor} />;
    case 'subscription':
      return <CalendarClock {...commonProps} color={iconColor} />;
    case 'reconcile':
      return <BookOpenCheck {...commonProps} color={iconColor} />;
    case 'kyc':
      return <IdCard {...commonProps} color={iconColor} />;
    case 'enterprise':
      return <Building2 {...commonProps} color={iconColor} />;
    case 'feedback':
    case 'myfeedback':
      return <Ticket {...commonProps} color={iconColor} />;
    case 'subAccounts':
      return <Users {...commonProps} color={iconColor} />;
    case 'setting':
      return <Settings {...commonProps} color={iconColor} />;
    // 下面这几个此前都没登记，一起落到 default 的 CircleUser——
    // 侧边栏上连着四五个一模一样的圆圈人形，等于没有图标。
    case 'group':
      return <UsersRound {...commonProps} color={iconColor} />;
    case 'playgroundAdmin':
      return <FlaskConical {...commonProps} color={iconColor} />;
    case 'bankTransfer':
      return <Landmark {...commonProps} color={iconColor} />;
    case 'moderationLogs':
      return <ShieldAlert {...commonProps} color={iconColor} />;
    case 'topup-package':
      return <PackagePlus {...commonProps} color={iconColor} />;
    default:
      // 兜底仍是 CircleUser。新增菜单时记得在上面登记一个图标，
      // 否则它会和其它未登记项长得一模一样。
      return <CircleUser {...commonProps} color={iconColor} />;
  }
}

// 获取模型分类
export const getModelCategories = (() => {
  let categoriesCache = null;
  let lastLocale = null;

  return (t) => {
    const currentLocale = i18next.language;
    if (categoriesCache && lastLocale === currentLocale) {
      return categoriesCache;
    }

    categoriesCache = {
      all: {
        label: t('全部模型'),
        icon: null,
        filter: () => true,
      },
      openai: {
        label: 'OpenAI',
        icon: <OpenAI />,
        filter: (model) =>
          model.model_name.toLowerCase().includes('gpt') ||
          model.model_name.toLowerCase().includes('dall-e') ||
          model.model_name.toLowerCase().includes('whisper') ||
          model.model_name.toLowerCase().includes('tts-1') ||
          model.model_name.toLowerCase().includes('text-embedding-3') ||
          model.model_name.toLowerCase().includes('text-moderation') ||
          model.model_name.toLowerCase().includes('babbage') ||
          model.model_name.toLowerCase().includes('davinci') ||
          model.model_name.toLowerCase().includes('curie') ||
          model.model_name.toLowerCase().includes('ada') ||
          model.model_name.toLowerCase().includes('o1') ||
          model.model_name.toLowerCase().includes('o3') ||
          model.model_name.toLowerCase().includes('o4'),
      },
      anthropic: {
        label: 'Anthropic',
        icon: <Claude.Color />,
        filter: (model) => model.model_name.toLowerCase().includes('claude'),
      },
      gemini: {
        label: 'Gemini',
        icon: <Gemini.Color />,
        filter: (model) =>
          model.model_name.toLowerCase().includes('gemini') ||
          model.model_name.toLowerCase().includes('gemma') ||
          model.model_name.toLowerCase().includes('learnlm') ||
          model.model_name.toLowerCase().startsWith('embedding-') ||
          model.model_name.toLowerCase().includes('text-embedding-004') ||
          model.model_name.toLowerCase().includes('imagen-4') ||
          model.model_name.toLowerCase().includes('veo-') ||
          model.model_name.toLowerCase().includes('aqa'),
      },
      moonshot: {
        label: 'Moonshot',
        icon: <Moonshot />,
        filter: (model) =>
          model.model_name.toLowerCase().includes('moonshot') ||
          model.model_name.toLowerCase().includes('kimi'),
      },
      zhipu: {
        label: t('智谱'),
        icon: <Zhipu.Color />,
        filter: (model) =>
          model.model_name.toLowerCase().includes('chatglm') ||
          model.model_name.toLowerCase().includes('glm-') ||
          model.model_name.toLowerCase().includes('cogview') ||
          model.model_name.toLowerCase().includes('cogvideo'),
      },
      qwen: {
        label: t('通义千问'),
        icon: <Qwen.Color />,
        filter: (model) => model.model_name.toLowerCase().includes('qwen'),
      },
      deepseek: {
        label: 'DeepSeek',
        icon: <DeepSeek.Color />,
        filter: (model) => model.model_name.toLowerCase().includes('deepseek'),
      },
      minimax: {
        label: 'MiniMax',
        icon: <Minimax.Color />,
        filter: (model) =>
          model.model_name.toLowerCase().includes('abab') ||
          model.model_name.toLowerCase().includes('minimax'),
      },
      baidu: {
        label: t('文心一言'),
        icon: <Wenxin.Color />,
        filter: (model) => model.model_name.toLowerCase().includes('ernie'),
      },
      xunfei: {
        label: t('讯飞星火'),
        icon: <Spark.Color />,
        filter: (model) => model.model_name.toLowerCase().includes('spark'),
      },
      midjourney: {
        label: 'Midjourney',
        icon: <Midjourney />,
        filter: (model) => model.model_name.toLowerCase().includes('mj_'),
      },
      tencent: {
        label: t('腾讯混元'),
        icon: <Hunyuan.Color />,
        filter: (model) => model.model_name.toLowerCase().includes('hunyuan'),
      },
      cohere: {
        label: 'Cohere',
        icon: <Cohere.Color />,
        filter: (model) =>
          model.model_name.toLowerCase().includes('command') ||
          model.model_name.toLowerCase().includes('c4ai-') ||
          model.model_name.toLowerCase().includes('embed-'),
      },
      cloudflare: {
        label: 'Cloudflare',
        icon: <Cloudflare.Color />,
        filter: (model) => model.model_name.toLowerCase().includes('@cf/'),
      },
      ai360: {
        label: t('360智脑'),
        icon: <Ai360.Color />,
        filter: (model) => model.model_name.toLowerCase().includes('360'),
      },
      jina: {
        label: 'Jina',
        icon: <Jina />,
        filter: (model) => model.model_name.toLowerCase().includes('jina'),
      },
      mistral: {
        label: 'Mistral AI',
        icon: <Mistral.Color />,
        filter: (model) =>
          model.model_name.toLowerCase().includes('mistral') ||
          model.model_name.toLowerCase().includes('codestral') ||
          model.model_name.toLowerCase().includes('pixtral') ||
          model.model_name.toLowerCase().includes('voxtral') ||
          model.model_name.toLowerCase().includes('magistral'),
      },
      xai: {
        label: 'xAI',
        icon: <XAI />,
        filter: (model) => model.model_name.toLowerCase().includes('grok'),
      },
      llama: {
        label: 'Llama',
        icon: <Ollama />,
        filter: (model) => model.model_name.toLowerCase().includes('llama'),
      },
      doubao: {
        label: t('豆包'),
        icon: <Doubao.Color />,
        filter: (model) => model.model_name.toLowerCase().includes('doubao'),
      },
      yi: {
        label: t('零一万物'),
        icon: <Yi.Color />,
        filter: (model) => model.model_name.toLowerCase().includes('yi'),
      },
    };

    lastLocale = currentLocale;
    return categoriesCache;
  };
})();

/**
 * 根据渠道类型返回对应的厂商图标
 * @param {number} channelType - 渠道类型值
 * @returns {JSX.Element|null} - 对应的厂商图标组件
 */
export function getChannelIcon(channelType) {
  const iconSize = 14;

  switch (channelType) {
    case 1: // OpenAI
    case 3: // Azure OpenAI
    case 57: // Codex
      return <OpenAI size={iconSize} />;
    case 2: // Midjourney Proxy
    case 5: // Midjourney Proxy Plus
      return <Midjourney size={iconSize} />;
    case 36: // Suno API
      return <Suno size={iconSize} />;
    case 4: // Ollama
      return <Ollama size={iconSize} />;
    case 14: // Anthropic Claude
    case 33: // AWS Claude
      return <Claude.Color size={iconSize} />;
    case 41: // Vertex AI
      return <Gemini.Color size={iconSize} />;
    case 34: // Cohere
      return <Cohere.Color size={iconSize} />;
    case 39: // Cloudflare
      return <Cloudflare.Color size={iconSize} />;
    case 43: // DeepSeek
      return <DeepSeek.Color size={iconSize} />;
    case 15: // 百度文心千帆
    case 46: // 百度文心千帆V2
      return <Wenxin.Color size={iconSize} />;
    case 17: // 阿里通义千问
      return <Qwen.Color size={iconSize} />;
    case 18: // 讯飞星火认知
      return <Spark.Color size={iconSize} />;
    case 16: // 智谱 ChatGLM
    case 26: // 智谱 GLM-4V
      return <Zhipu.Color size={iconSize} />;
    case 24: // Google Gemini
    case 11: // Google PaLM2
      return <Gemini.Color size={iconSize} />;
    case 47: // Xinference
      return <Xinference.Color size={iconSize} />;
    case 25: // Moonshot
      return <Moonshot size={iconSize} />;
    case 27: // Perplexity
      return <Perplexity.Color size={iconSize} />;
    case 20: // OpenRouter
      return <OpenRouter size={iconSize} />;
    case 19: // 360 智脑
      return <Ai360.Color size={iconSize} />;
    case 23: // 腾讯混元
      return <Hunyuan.Color size={iconSize} />;
    case 31: // 零一万物
      return <Yi.Color size={iconSize} />;
    case 35: // MiniMax
      return <Minimax.Color size={iconSize} />;
    case 37: // Dify
      return <Dify.Color size={iconSize} />;
    case 38: // Jina
      return <Jina size={iconSize} />;
    case 40: // SiliconCloud
      return <SiliconCloud.Color size={iconSize} />;
    case 42: // Mistral AI
      return <Mistral.Color size={iconSize} />;
    case 45: // 字节火山方舟、豆包通用
      return <Doubao.Color size={iconSize} />;
    case 48: // xAI
      return <XAI size={iconSize} />;
    case 49: // Coze
      return <Coze size={iconSize} />;
    case 50: // 可灵 Kling
      return <Kling.Color size={iconSize} />;
    case 51: // 即梦 Jimeng
      return <Jimeng.Color size={iconSize} />;
    case 54: // 豆包视频 Doubao Video
      return <Doubao.Color size={iconSize} />;
    case 56: // Replicate
      return <Replicate size={iconSize} />;
    case 8: // 自定义渠道
    case 22: // 知识库：FastGPT
      return <FastGPT.Color size={iconSize} />;
    case 21: // 知识库：AI Proxy
    case 44: // 嵌入模型：MokaAI M3E
    default:
      return null; // 未知类型或自定义渠道不显示图标
  }
}

/**
 * 根据图标名称动态获取 LobeHub 图标组件
 * 支持：
 * - 基础："OpenAI"、"OpenAI.Color" 等
 * - 额外属性（点号链式）："OpenAI.Avatar.type={'platform'}"、"OpenRouter.Avatar.shape={'square'}"
 * - 继续兼容第二参数 size；若字符串里有 size=，以字符串为准
 * @param {string} iconName - 图标名称/描述
 * @param {number} size - 图标大小，默认为 14
 * @returns {JSX.Element} - 对应的图标组件或 Avatar
 */
export function getLobeHubIcon(iconName, size = 14) {
  if (typeof iconName === 'string') iconName = iconName.trim();
  // 如果没有图标名称，返回 Avatar
  if (!iconName) {
    return <Avatar size='extra-extra-small'>?</Avatar>;
  }

  // 解析组件路径与点号链式属性
  const segments = String(iconName).split('.');
  const baseKey = segments[0];
  const BaseIcon = LobeIcons[baseKey];

  let IconComponent = undefined;
  let propStartIndex = 1;

  if (BaseIcon && segments.length > 1 && BaseIcon[segments[1]]) {
    IconComponent = BaseIcon[segments[1]];
    propStartIndex = 2;
  } else {
    IconComponent = LobeIcons[baseKey];
    propStartIndex = 1;
  }

  // 失败兜底
  if (
    !IconComponent ||
    (typeof IconComponent !== 'function' && typeof IconComponent !== 'object')
  ) {
    const firstLetter = String(iconName).charAt(0).toUpperCase();
    return <Avatar size='extra-extra-small'>{firstLetter}</Avatar>;
  }

  // 解析点号链式属性，形如：key={...}、key='...'、key="..."、key=123、key、key=true/false
  const props = {};

  const parseValue = (raw) => {
    if (raw == null) return true;
    let v = String(raw).trim();
    // 去除一层花括号包裹
    if (v.startsWith('{') && v.endsWith('}')) {
      v = v.slice(1, -1).trim();
    }
    // 去除引号
    if (
      (v.startsWith('"') && v.endsWith('"')) ||
      (v.startsWith("'") && v.endsWith("'"))
    ) {
      return v.slice(1, -1);
    }
    // 布尔
    if (v === 'true') return true;
    if (v === 'false') return false;
    // 数字
    if (/^-?\d+(?:\.\d+)?$/.test(v)) return Number(v);
    // 其他原样返回字符串
    return v;
  };

  for (let i = propStartIndex; i < segments.length; i++) {
    const seg = segments[i];
    if (!seg) continue;
    const eqIdx = seg.indexOf('=');
    if (eqIdx === -1) {
      props[seg.trim()] = true;
      continue;
    }
    const key = seg.slice(0, eqIdx).trim();
    const valRaw = seg.slice(eqIdx + 1).trim();
    props[key] = parseValue(valRaw);
  }

  // 兼容第二参数 size，若字符串中未显式指定 size，则使用函数入参
  if (props.size == null && size != null) props.size = size;

  return <IconComponent {...props} />;
}

const oauthProviderIconMap = {
  github: SiGithub,
  gitlab: SiGitlab,
  gitea: SiGitea,
  google: SiGoogle,
  discord: SiDiscord,
  facebook: SiFacebook,
  linkedin: SiLinkedin,
  x: SiX,
  twitter: SiX,
  slack: SiSlack,
  telegram: SiTelegram,
  wechat: SiWechat,
  keycloak: SiKeycloak,
  nextcloud: SiNextcloud,
  authentik: SiAuthentik,
  openid: SiOpenid,
  okta: SiOkta,
  auth0: SiAuth0,
  atlassian: SiAtlassian,
  bitbucket: SiBitbucket,
  notion: SiNotion,
  twitch: SiTwitch,
  reddit: SiReddit,
  dropbox: SiDropbox,
};

function isHttpUrl(value) {
  return /^https?:\/\//i.test(value || '');
}

function isSimpleEmoji(value) {
  if (!value) return false;
  const trimmed = String(value).trim();
  return trimmed.length > 0 && trimmed.length <= 4 && !isHttpUrl(trimmed);
}

function normalizeOAuthIconKey(raw) {
  return raw
    .trim()
    .toLowerCase()
    .replace(/^ri:/, '')
    .replace(/^react-icons:/, '')
    .replace(/^si:/, '');
}

/**
 * Render custom OAuth provider icon with react-icons or URL/emoji fallback.
 * Supported formats:
 * - react-icons simple key: github / gitlab / google / keycloak
 * - prefixed key: ri:github / si:github
 * - full URL image: https://example.com/logo.png
 * - emoji: 🐱
 */
export function getOAuthProviderIcon(iconName, size = 20) {
  const raw = String(iconName || '').trim();
  const iconSize = Number(size) > 0 ? Number(size) : 20;

  if (!raw) {
    return <Layers size={iconSize} color='var(--semi-color-text-2)' />;
  }

  if (isHttpUrl(raw)) {
    return (
      <img
        src={raw}
        alt='provider icon'
        width={iconSize}
        height={iconSize}
        style={{ borderRadius: 4, objectFit: 'cover' }}
      />
    );
  }

  if (isSimpleEmoji(raw)) {
    return (
      <span
        style={{
          width: iconSize,
          height: iconSize,
          lineHeight: `${iconSize}px`,
          textAlign: 'center',
          display: 'inline-block',
          fontSize: Math.max(Math.floor(iconSize * 0.8), 14),
        }}
      >
        {raw}
      </span>
    );
  }

  const key = normalizeOAuthIconKey(raw);
  const IconComp = oauthProviderIconMap[key];
  if (IconComp) {
    return <IconComp size={iconSize} />;
  }

  return (
    <Avatar size='extra-extra-small'>{raw.charAt(0).toUpperCase()}</Avatar>
  );
}

// 颜色列表
const colors = [
  'amber',
  'blue',
  'cyan',
  'green',
  'grey',
  'indigo',
  'light-blue',
  'lime',
  'orange',
  'pink',
  'purple',
  'red',
  'teal',
  'violet',
  'yellow',
];

// 基础10色色板 (N ≤ 10)
const baseColors = [
  '#1664FF', // 主色
  '#1AC6FF',
  '#FF8A00',
  '#3CC780',
  '#7442D4',
  '#FFC400',
  '#304D77',
  '#B48DEB',
  '#009488',
  '#FF7DDA',
];

// 扩展20色色板 (10 < N ≤ 20)
const extendedColors = [
  '#1664FF',
  '#B2CFFF',
  '#1AC6FF',
  '#94EFFF',
  '#FF8A00',
  '#FFCE7A',
  '#3CC780',
  '#B9EDCD',
  '#7442D4',
  '#DDC5FA',
  '#FFC400',
  '#FAE878',
  '#304D77',
  '#8B959E',
  '#B48DEB',
  '#EFE3FF',
  '#009488',
  '#59BAA8',
  '#FF7DDA',
  '#FFCFEE',
];

// 模型颜色映射
export const modelColorMap = {
  'dall-e': 'rgb(147,112,219)', // 深紫色
  // 'dall-e-2': 'rgb(147,112,219)', // 介于紫色和蓝色之间的色调
  'dall-e-3': 'rgb(153,50,204)', // 介于紫罗兰和洋红之间的色调
  'gpt-3.5-turbo': 'rgb(184,227,167)', // 浅绿色
  // 'gpt-3.5-turbo-0301': 'rgb(131,220,131)', // 亮绿色
  'gpt-3.5-turbo-0613': 'rgb(60,179,113)', // 海洋绿
  'gpt-3.5-turbo-1106': 'rgb(32,178,170)', // 浅海洋绿
  'gpt-3.5-turbo-16k': 'rgb(149,252,206)', // 淡橙色
  'gpt-3.5-turbo-16k-0613': 'rgb(119,255,214)', // 淡桃
  'gpt-3.5-turbo-instruct': 'rgb(175,238,238)', // 粉蓝色
  'gpt-4': 'rgb(135,206,235)', // 天蓝色
  // 'gpt-4-0314': 'rgb(70,130,180)', // 钢蓝色
  'gpt-4-0613': 'rgb(100,149,237)', // 矢车菊蓝
  'gpt-4-1106-preview': 'rgb(30,144,255)', // 道奇蓝
  'gpt-4-0125-preview': 'rgb(2,177,236)', // 深天蓝
  'gpt-4-turbo-preview': 'rgb(2,177,255)', // 深天蓝
  'gpt-4-32k': 'rgb(104,111,238)', // 中紫色
  // 'gpt-4-32k-0314': 'rgb(90,105,205)', // 暗灰蓝色
  'gpt-4-32k-0613': 'rgb(61,71,139)', // 暗蓝灰色
  'gpt-4-all': 'rgb(65,105,225)', // 皇家蓝
  'gpt-4-gizmo-*': 'rgb(0,0,255)', // 纯蓝色
  'gpt-4-vision-preview': 'rgb(25,25,112)', // 午夜蓝
  'text-ada-001': 'rgb(255,192,203)', // 粉红色
  'text-babbage-001': 'rgb(255,160,122)', // 浅珊瑚色
  'text-curie-001': 'rgb(219,112,147)', // 苍紫罗兰色
  // 'text-davinci-002': 'rgb(199,21,133)', // 中紫罗兰红色
  'text-davinci-003': 'rgb(219,112,147)', // 苍紫罗兰色（与Curie相同，表示同一个系列）
  'text-davinci-edit-001': 'rgb(255,105,180)', // 热粉色
  'text-embedding-ada-002': 'rgb(255,182,193)', // 浅粉红
  'text-embedding-v1': 'rgb(255,174,185)', // 浅粉红色（略有区别）
  'text-moderation-latest': 'rgb(255,130,171)', // 强粉色
  'text-moderation-stable': 'rgb(255,160,122)', // 浅珊瑚色（与Babbage相同，表示同一类功能）
  'tts-1': 'rgb(255,140,0)', // 深橙色
  'tts-1-1106': 'rgb(255,165,0)', // 橙色
  'tts-1-hd': 'rgb(255,215,0)', // 金色
  'tts-1-hd-1106': 'rgb(255,223,0)', // 金黄色（略有区别）
  'whisper-1': 'rgb(245,245,220)', // 米色
  'claude-3-opus-20240229': 'rgb(255,132,31)', // 橙红色
  'claude-3-sonnet-20240229': 'rgb(253,135,93)', // 橙色
  'claude-3-haiku-20240307': 'rgb(255,175,146)', // 浅橙色
};

export function modelToColor(modelName) {
  // 1. 如果模型在预定义的 modelColorMap 中，使用预定义颜色
  if (modelColorMap[modelName]) {
    return modelColorMap[modelName];
  }

  // 2. 生成一个稳定的数字作为索引
  let hash = 0;
  for (let i = 0; i < modelName.length; i++) {
    hash = (hash << 5) - hash + modelName.charCodeAt(i);
    hash = hash & hash; // Convert to 32-bit integer
  }
  hash = Math.abs(hash);

  // 3. 根据模型名称长度选择不同的色板
  const colorPalette = modelName.length > 10 ? extendedColors : baseColors;

  // 4. 使用hash值选择颜色
  const index = hash % colorPalette.length;
  return colorPalette[index];
}

export function stringToColor(str) {
  let sum = 0;
  for (let i = 0; i < str.length; i++) {
    sum += str.charCodeAt(i);
  }
  let i = sum % colors.length;
  return colors[i];
}

// 渲染带有模型图标的标签
export function renderModelTag(modelName, options = {}) {
  const {
    color,
    size = 'default',
    shape = 'circle',
    onClick,
    suffixIcon,
  } = options;

  const categories = getModelCategories(i18next.t);
  let icon = null;

  for (const [key, category] of Object.entries(categories)) {
    if (key !== 'all' && category.filter({ model_name: modelName })) {
      icon = category.icon;
      break;
    }
  }

  return (
    <Tag
      color={color || stringToColor(modelName)}
      prefixIcon={icon}
      suffixIcon={suffixIcon}
      size={size}
      shape={shape}
      onClick={onClick}
    >
      {modelName}
    </Tag>
  );
}

export function renderText(text, limit) {
  if (text.length > limit) {
    return text.slice(0, limit - 3) + '...';
  }
  return text;
}

/**
 * Render group tags based on the input group string
 * @param {string} group - The input group string
 * @returns {JSX.Element} - The rendered group tags
 */
export function renderGroup(group) {
  if (group === '') {
    return (
      <Tag key='default' color='white' shape='circle'>
        {i18next.t('用户分组')}
      </Tag>
    );
  }

  const tagColors = {
    vip: 'yellow',
    pro: 'yellow',
    svip: 'red',
    premium: 'red',
  };

  const groups = group.split(',').sort();

  return (
    <span key={group}>
      {groups.map((group) => (
        <Tag
          color={tagColors[group] || stringToColor(group)}
          key={group}
          shape='circle'
          onClick={async (event) => {
            event.stopPropagation();
            if (await copy(group)) {
              showSuccess(i18next.t('已复制：') + group);
            } else {
              Modal.error({
                title: i18next.t('无法复制到剪贴板，请手动复制'),
                content: group,
              });
            }
          }}
        >
          {group}
        </Tag>
      ))}
    </span>
  );
}

// isBaseOnly：该分组配了「分组内按模型折扣」，倍率不再是整组一个数，
// 这里给出的只是基准值，否则用户会拿它当准数去反算每个模型的价格。
//
// 刻意不用「起」这类下界措辞：折扣（multiply < 1）会让实际倍率低于基准，
// 方向正好相反。
export function renderRatio(ratio, isBaseOnly = false) {
  let color = 'green';
  if (ratio > 5) {
    color = 'red';
  } else if (ratio > 3) {
    color = 'orange';
  } else if (ratio > 1) {
    color = 'blue';
  }
  return (
    <Tag color={color}>
      {ratio}x {isBaseOnly ? i18next.t('基准倍率') : i18next.t('倍率')}
    </Tag>
  );
}

const measureTextWidth = (
  text,
  style = {
    fontSize: '14px',
    fontFamily:
      '-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif',
  },
  containerWidth,
) => {
  const span = document.createElement('span');

  span.style.visibility = 'hidden';
  span.style.position = 'absolute';
  span.style.whiteSpace = 'nowrap';
  span.style.fontSize = style.fontSize;
  span.style.fontFamily = style.fontFamily;

  span.textContent = text;

  document.body.appendChild(span);
  const width = span.offsetWidth;

  document.body.removeChild(span);

  return width;
};

export function truncateText(text, maxWidth = 200) {
  const isMobileScreen = window.matchMedia(
    `(max-width: ${MOBILE_BREAKPOINT - 1}px)`,
  ).matches;
  if (!isMobileScreen) {
    return text;
  }
  if (!text) return text;

  try {
    // Handle percentage-based maxWidth
    let actualMaxWidth = maxWidth;
    if (typeof maxWidth === 'string' && maxWidth.endsWith('%')) {
      const percentage = parseFloat(maxWidth) / 100;
      // Use window width as fallback container width
      actualMaxWidth = window.innerWidth * percentage;
    }

    const width = measureTextWidth(text);
    if (width <= actualMaxWidth) return text;

    let left = 0;
    let right = text.length;
    let result = text;

    while (left <= right) {
      const mid = Math.floor((left + right) / 2);
      const truncated = text.slice(0, mid) + '...';
      const currentWidth = measureTextWidth(truncated);

      if (currentWidth <= actualMaxWidth) {
        result = truncated;
        left = mid + 1;
      } else {
        right = mid - 1;
      }
    }

    return result;
  } catch (error) {
    console.warn(
      'Text measurement failed, falling back to character count',
      error,
    );
    if (text.length > 20) {
      return text.slice(0, 17) + '...';
    }
    return text;
  }
}

// 体验区模型下拉的选项渲染：模型名 + 运营在体验区管理里写的备注（该模型在当前玩法下
// 适合什么场景）。noteOf 见 hooks/common/useModelNotes；没有备注的模型只显示名字，
// 与默认渲染视觉一致。
export const makeModelOptionRenderer =
  (noteOf) =>
  ({ disabled, selected, focused, value, label, onClick, onMouseEnter }) => {
    const note = noteOf ? noteOf(value) : '';
    return (
      <div
        style={{
          display: 'flex',
          flexDirection: 'column',
          gap: '2px',
          padding: '8px 16px',
          cursor: disabled ? 'not-allowed' : 'pointer',
          opacity: disabled ? 0.5 : 1,
          backgroundColor: selected
            ? 'var(--semi-color-primary-light-default)'
            : focused
              ? 'var(--semi-color-fill-0)'
              : 'transparent',
        }}
        onClick={() => !disabled && onClick && onClick()}
        onMouseEnter={(e) => !disabled && onMouseEnter && onMouseEnter(e)}
      >
        <Typography.Text strong type={disabled ? 'tertiary' : undefined}>
          {label ?? value}
        </Typography.Text>
        {note && (
          <Typography.Text type='secondary' size='small'>
            {note}
          </Typography.Text>
        )}
      </div>
    );
  };

export const renderGroupOption = (item) => {
  const {
    disabled,
    selected,
    label,
    value,
    focused,
    className,
    style,
    onMouseEnter,
    onClick,
    empty,
    emptyContent,
    ...rest
  } = item;

  const baseStyle = {
    display: 'flex',
    justifyContent: 'space-between',
    alignItems: 'center',
    padding: '8px 16px',
    cursor: disabled ? 'not-allowed' : 'pointer',
    backgroundColor: focused ? 'var(--semi-color-fill-0)' : 'transparent',
    opacity: disabled ? 0.5 : 1,
    ...(selected && {
      backgroundColor: 'var(--semi-color-primary-light-default)',
    }),
    '&:hover': {
      backgroundColor: !disabled && 'var(--semi-color-fill-1)',
    },
  };

  const handleClick = () => {
    if (!disabled && onClick) {
      onClick();
    }
  };

  const handleMouseEnter = (e) => {
    if (!disabled && onMouseEnter) {
      onMouseEnter(e);
    }
  };

  return (
    <div
      style={baseStyle}
      onClick={handleClick}
      onMouseEnter={handleMouseEnter}
    >
      <div style={{ display: 'flex', flexDirection: 'column', gap: '4px' }}>
        <Typography.Text strong type={disabled ? 'tertiary' : undefined}>
          {value}
        </Typography.Text>
        <Typography.Text type='secondary' size='small'>
          {label}
        </Typography.Text>
      </div>
      {item.ratio && renderRatio(item.ratio, item.hasModelRatio)}
    </div>
  );
};

export function renderNumber(num) {
  if (num >= 1000000000) {
    return (num / 1000000000).toFixed(1) + 'B';
  } else if (num >= 1000000) {
    return (num / 1000000).toFixed(1) + 'M';
  } else if (num >= 10000) {
    return (num / 1000).toFixed(1) + 'k';
  } else {
    return num;
  }
}

export function renderQuotaNumberWithDigit(num, digits = 2) {
  if (typeof num !== 'number' || isNaN(num)) {
    return 0;
  }
  const quotaDisplayType = localStorage.getItem('quota_display_type') || 'USD';
  num = num.toFixed(digits);
  if (quotaDisplayType === 'CNY') {
    return '¥' + num;
  } else if (quotaDisplayType === 'USD') {
    return '$' + num;
  } else if (quotaDisplayType === 'CUSTOM') {
    const statusStr = localStorage.getItem('status');
    let symbol = '¤';
    try {
      if (statusStr) {
        const s = JSON.parse(statusStr);
        symbol = s?.custom_currency_symbol || symbol;
      }
    } catch (e) {}
    return symbol + num;
  } else {
    return num;
  }
}

export function renderNumberWithPoint(num) {
  if (num === undefined) return '';
  num = num.toFixed(2);
  if (num >= 100000) {
    // Convert number to string to manipulate it
    let numStr = num.toString();
    // Find the position of the decimal point
    let decimalPointIndex = numStr.indexOf('.');

    let wholePart = numStr;
    let decimalPart = '';

    // If there is a decimal point, split the number into whole and decimal parts
    if (decimalPointIndex !== -1) {
      wholePart = numStr.slice(0, decimalPointIndex);
      decimalPart = numStr.slice(decimalPointIndex);
    }

    // Take the first two and last two digits of the whole number part
    let shortenedWholePart = wholePart.slice(0, 2) + '..' + wholePart.slice(-2);

    // Return the formatted number
    return shortenedWholePart + decimalPart;
  }

  // If the number is less than 100,000, return it unmodified
  return num;
}

// quota → 展示币种金额的分子：一元人民币对应的 quota。金额换算一律
// `quota / quota_per_yuan × ratePerCny`，CNY 模式下**不再**乘汇率。
// getQuotaPerYuan / getDisplayCurrency 都放在 helpers/quota.js，全站只有那一份换算率。
export { getQuotaPerYuan };

// 表达式版本前缀的解析：定义在 helpers/exprVersion.js（叶子模块，供定价页与
// helpers/exprPrice.js 共用），这里再导出保持原有的导入路径可用。
export { stripExprVersion };

// 入参是**美元金额**（渠道余额是上游美元余额，channels.balance 不在单位迁移清单里），
// TOKENS 展示模式下换成 quota 数。人民币金额的同类换算见 renderDisplayAmountFromCny。
// 汇率必须走 getQuotaPerUnit()：直接读 localStorage 在键缺失时得到 NaN，
// 整列金额会变成 "NaN"；该函数与 quota.js 的「1 美元对应的 quota」口径同源。
export function renderUnitWithQuota(quota) {
  return getQuotaPerUnit() * parseFloat(quota);
}

export function getQuotaWithUnit(quota, digits = 6) {
  const { ratePerCny } = getDisplayCurrency();
  return ((quota / getQuotaPerYuan()) * ratePerCny).toFixed(digits);
}

export function renderQuotaWithAmount(amount) {
  const quotaDisplayType = localStorage.getItem('quota_display_type') || 'USD';
  if (quotaDisplayType === 'TOKENS') {
    return renderNumber(renderUnitWithQuota(amount));
  }

  const numericAmount = Number(amount);
  const formattedAmount = Number.isFinite(numericAmount)
    ? numericAmount.toFixed(2)
    : amount;

  if (quotaDisplayType === 'CNY') {
    return '¥' + formattedAmount;
  } else if (quotaDisplayType === 'CUSTOM') {
    const statusStr = localStorage.getItem('status');
    let symbol = '¤';
    try {
      if (statusStr) {
        const s = JSON.parse(statusStr);
        symbol = s?.custom_currency_symbol || symbol;
      }
    } catch (e) {}
    return symbol + formattedAmount;
  }
  return '$' + formattedAmount;
}

/**
 * 获取当前货币配置信息（**以美元为基准**：`rate` = 1 美元等于多少展示币种）。
 *
 * 只给「金额本身就是美元」的地方用：充值/余额这类还按美元记数的输入框与标签，
 * 公式保持不变（设计文档 §1.4 / §3.4）。价格与额度花费一律走 getDisplayCurrency()
 * （那是以人民币为基准的，`ratePerCny` = 1 元等于多少展示币种）。
 *
 * 两者不是倒数关系：CNY 模式下 getDisplayCurrency().ratePerCny = 1，
 * 而这里的 rate 是汇率。别把它们互换。
 *
 * @returns {Object} - { symbol, rate, type }
 */
export function getCurrencyConfig() {
  const quotaDisplayType = localStorage.getItem('quota_display_type') || 'USD';
  const statusStr = localStorage.getItem('status');

  let symbol = '$';
  let rate = 1;

  if (quotaDisplayType === 'CNY') {
    symbol = '¥';
    try {
      if (statusStr) {
        const s = JSON.parse(statusStr);
        rate = getUsdExchangeRate();
      }
    } catch (e) {}
  } else if (quotaDisplayType === 'CUSTOM') {
    try {
      if (statusStr) {
        const s = JSON.parse(statusStr);
        symbol = s?.custom_currency_symbol || '¤';
        rate = s?.custom_currency_exchange_rate || 1;
      }
    } catch (e) {}
  }

  return { symbol, rate, type: quotaDisplayType };
}

/**
 * 将人民币金额转换为当前选择的货币
 * @param {number} cnyAmount - 人民币金额
 * @param {number} digits - 小数位数
 * @returns {string} - 格式化后的货币字符串
 */
export function convertCNYToCurrency(cnyAmount, digits = 2) {
  const { symbol, ratePerCny } = getDisplayCurrency();
  const convertedAmount = cnyAmount * ratePerCny;
  return symbol + convertedAmount.toFixed(digits);
}

export function renderQuota(quota, digits = 2) {
  const quotaDisplayType = localStorage.getItem('quota_display_type') || 'USD';
  if (quotaDisplayType === 'TOKENS') {
    return renderNumber(quota);
  }
  const { symbol, ratePerCny } = getDisplayCurrency();
  // 人民币金额 = quota / quota_per_yuan；再折成展示币种。CNY 模式下 ratePerCny = 1，
  // 不再乘汇率（旧实现是 quota / QPU × 汇率，等价但多绕一次汇率）。
  const value = (quota / getQuotaPerYuan()) * ratePerCny;
  const fixedResult = value.toFixed(digits);
  if (parseFloat(fixedResult) === 0 && quota > 0 && value > 0) {
    const minValue = Math.pow(10, -digits);
    return symbol + minValue.toFixed(digits);
  }
  return symbol + fixedResult;
}

export function renderQuotaTrimmed(quota, digits = 9, sourceRate) {
  const quotaDisplayType = localStorage.getItem('quota_display_type') || 'USD';
  if (quotaDisplayType === 'TOKENS') {
    return renderNumber(quota);
  }
  const { symbol, ratePerCny } = getDisplayCurrency(sourceRate);
  const value = (quota / getQuotaPerYuan()) * ratePerCny;
  const text = formatCompactAmount(value, digits);
  if (text === '0' && quota > 0) {
    return symbol + (10 ** -digits).toFixed(digits);
  }
  return `${symbol}${text}`;
}

function isValidGroupRatio(ratio) {
  return Number.isFinite(ratio) && ratio !== -1;
}

/**
 * Helper function to get effective ratio and label
 * @param {number} groupRatio - The default group ratio
 * @param {number} user_group_ratio - The user-specific group ratio
 * @returns {Object} - Object containing { ratio, label, useUserGroupRatio }
 */
function getEffectiveRatio(groupRatio, user_group_ratio) {
  const useUserGroupRatio = isValidGroupRatio(user_group_ratio);
  const ratioLabel = useUserGroupRatio
    ? i18next.t('专属倍率')
    : i18next.t('分组倍率');
  const effectiveRatio = useUserGroupRatio ? user_group_ratio : groupRatio;

  return {
    ratio: effectiveRatio,
    label: ratioLabel,
    useUserGroupRatio: useUserGroupRatio,
  };
}

function getQuotaDisplayType() {
  return localStorage.getItem('quota_display_type') || 'USD';
}

function resolveBillingDisplayMode(displayMode, modelPrice = -1) {
  if (modelPrice !== -1) {
    return 'price';
  }
  if (getQuotaDisplayType() === 'TOKENS') {
    return 'ratio';
  }
  return displayMode === 'ratio' ? 'ratio' : 'price';
}

function isPriceDisplayMode(displayMode, modelPrice = -1) {
  return resolveBillingDisplayMode(displayMode, modelPrice) === 'price';
}

function shouldUseRatioBillingProcess(modelPrice = -1) {
  return modelPrice === -1 && getQuotaDisplayType() === 'TOKENS';
}

function formatCompactDisplayPrice(cnyAmount, sourceRate, digits = 6) {
  const { symbol, ratePerCny } = getDisplayCurrency(sourceRate);
  const amount = Number((cnyAmount * ratePerCny).toFixed(digits));
  return `${symbol}${amount}`;
}

// 金额的「去掉末尾的 0」写法（¥0.00000256 → ¥0.00000256、¥0.00084000 → ¥0.00084）。
// 不能借道 Number()：小于 1e-6 的数会被写成指数（1e-9），1 quota = ¥1e-9 之后必然出现。
function formatCompactAmount(value, digits = 9) {
  const fixed = roundToDisplay(value, digits).toFixed(digits);
  if (!fixed.includes('.')) return fixed;
  return fixed.replace(/0+$/, '').replace(/\.$/, '');
}

function appendPricePart(parts, condition, key, vars) {
  if (!condition) {
    return;
  }
  parts.push(i18next.t(key, vars));
}

function joinBillingSummary(parts) {
  return parts.filter(Boolean).join('，');
}

function getGroupRatioText(groupRatio, user_group_ratio, ratioTypeOverride) {
  const { ratio, label } = getEffectiveRatio(groupRatio, user_group_ratio);
  return i18next.t('{{ratioType}} {{ratio}}x', {
    ratioType: ratioTypeOverride ?? label,
    ratio,
  });
}

// 时段价的分量键（与后端 timeFactorComponents / types.ScaleComponent 同一份名单）。
// 名单外的价格项（Web 搜索、文件搜索、图片生成调用等加价项）没有自己的分量
// 系数，它们乘的是含 input 系数的整单倍率，有效系数就是 f_in。
const TIME_FACTOR_COMPONENTS = new Set([
  'input',
  'output',
  'cache',
  'create_cache',
  'image',
  'audio_input',
  'audio_output',
  'per_call',
]);

// 分时价日志的倍率三件套，六个渲染函数共用：
//   ratio       —— 算式/展示倍率，恒为「常规终值」：有时段 = final/f_in，
//                  无时段 = final 原值。它包含专属倍率、模型规则、用户档全部层，
//                  与分量展示价配平；专属倍率只是 Layer-1 基准，叠加规则后
//                  不等于终值，不能拿来当乘数（否则漏掉模型规则的折扣）。
//   ratioType   —— 标签。仅当「专属倍率是唯一的非常规层」（终值 ≈ special）
//                  才叫「专属倍率」；叠加了模型/用户档规则时标「专属倍率×规则」，
//                  避免把复合值冒充成专属倍率本身。
//   userRatio   —— 传给 getGroupRatioText 的 user_group_ratio；复合时置无效，
//                  防止它内部的 getEffectiveRatio 再把 special 顶回来。
function billingRatioView(groupRatioFinal, userGroupRatio, timeFactors) {
  const tfd = timeFactorDisplay({ time_factors: timeFactors });
  const { ratio: effective, useUserGroupRatio } = getEffectiveRatio(
    groupRatioFinal,
    userGroupRatio,
  );
  const eq = tfd ? groupRatioFinal / tfd.fIn : groupRatioFinal;
  // group_ratio 缺失时退回 effective（专属优先），与旧行为一致，不产 NaN。
  const safeEq = Number.isFinite(eq) ? eq : effective;
  const composite =
    useUserGroupRatio && Math.abs(safeEq - userGroupRatio) > 1e-9;
  return {
    tfd,
    ratio: safeEq,
    ratioType: composite
      ? '专属倍率×规则'
      : useUserGroupRatio
        ? '专属倍率'
        : '分组倍率',
    userRatio: composite ? -1 : userGroupRatio,
  };
}

// 分时价展示归一。后端 other.time_factors 是命中时段的分量系数表
// （分量 → 相对常规目录价的倍率；未配置的分量不随时段变）。
//
// 展示口径统一改写成「该时段目录价 × 常规倍率」：
//   · 分量价 = 基础价 × factors[c]（名单内缺省按 1，保持常规价语义）
//   · 非分量加价项 × f_in（它们随整单倍率走，没有自己的分量系数）
//   · 分组倍率 = group_ratio / f_in，即不含时段的常规终值
//
// 恒等式 price×f_c×(final/f_in) = price×final×(f_c/f_in)，与后端
// types.ScaleComponent 逐位一致——改写后每个分量的乘积不变，
// 只是把「基础价 × 含时段的混合倍率」拆成了用户能读懂的两层。
// 无时段规则时时间因子缺省，返回 null，所有展示原样。
export function timeFactorDisplay(other) {
  const tf = other?.time_factors;
  if (tf == null || typeof tf !== 'object') return null;
  const num = (v) => {
    const n = Number(v);
    return Number.isFinite(n) && n > 0 ? n : null;
  };
  const fIn = num(tf.input) ?? 1;
  const hasAny = Object.values(tf).some((v) => num(v) !== null);
  if (!hasAny) return null;
  return {
    fIn,
    scale(component) {
      const v = num(tf[component]);
      if (v !== null) return v;
      return TIME_FACTOR_COMPONENTS.has(component) ? 1 : fIn;
    },
  };
}

function formatRatioValue(value, digits = 6) {
  const num = Number(value);
  if (!Number.isFinite(num)) {
    return 0;
  }
  return Number(num.toFixed(digits));
}

// 计费过程的金额（人民币）按展示模式渲染。
// TOKENS 展示下显示成 quota 数 = 人民币 × quota_per_yuan，取整后与花费列（logs.quota）
// 同口径；其余币种按 ratePerCny 折算，与合计同一个格式。
//
// 不复用 renderQuotaWithAmount：那个函数的入参是「已经是美元/展示币种」的金额
// （渠道余额、充值额度的输入框），两者不可互换。
function renderDisplayAmountFromCny(cnyAmount, sourceRate, digits = 9) {
  const value = Number(cnyAmount || 0);
  const roundedValue = roundToDisplay(value, digits);
  if (getQuotaDisplayType() === 'TOKENS') {
    return renderNumber(Math.round(roundedValue * getQuotaPerYuan()));
  }
  const { symbol, ratePerCny } = getDisplayCurrency(sourceRate);
  return `${symbol}${formatCompactAmount(value * ratePerCny, digits)}`;
}

// 单价的显示格式：最多 6 位小数，去掉末尾的 0（¥14.6 而不是 ¥14.600000）。
// 单价本身是「¥/百万 tokens」「¥/次」这类小数很长的数，定宽反而读不出精度。
function formatBillingDisplayPrice(cnyAmount, ratePerCny, digits = 6) {
  return String(roundToDisplay(Number(cnyAmount || 0) * ratePerCny, digits));
}

/**
 * 按显示精度四舍五入，远离零——与后端 `decimal.Round(0)` 同向。
 *
 * 不能用 toFixed 承担舍入：它是「先取二进制近似，再按近似值决定进位」，落在边界上
 * 的数会被推到错误的一侧。这里把值放大到精度网格上，加一个相对 Number.EPSILON 的
 * 修正吸收浮点噪声，再 Math.round；符号单独处理，因为 Math.round(-0.5) 得到的是 -0
 * （向 +∞ 取整），而我们要的是远离零的 -1。
 *
 * @param {number} value - 已是显示币种的金额（人民币金额请先乘 ratePerCny）
 * @param {number} digits - 小数位数，默认 9（与 1 quota = ¥0.000000001 同一网格）
 * @returns {number} 舍入后的数值（需要固定位数的文本时由调用方再 toFixed）
 */
export function roundToDisplay(value, digits = 9) {
  const num = Number(value);
  if (!Number.isFinite(num) || num === 0) return num;
  const factor = 10 ** digits;
  const scaled = num * factor;
  const corrected = scaled + scaled * Number.EPSILON;
  return (Math.sign(corrected) * Math.round(Math.abs(corrected))) / factor;
}

// 计费过程的「合计」按日志原本的 quota 网格舍入，并去掉末尾的 0。
function formatBillingDisplayTotal(
  cnyAmount,
  ratePerCny,
  totalRoundDigits = 9,
) {
  return formatCompactAmount(cnyAmount * ratePerCny, totalRoundDigits);
}

function buildBillingText(key, vars) {
  return i18next.t(key, vars);
}

function buildBillingPriceText(
  key,
  { symbol, cnyAmount, ratePerCny, amountKey = 'price', digits = 6, ...vars },
) {
  return buildBillingText(key, {
    symbol,
    [amountKey]: formatBillingDisplayPrice(cnyAmount, ratePerCny, digits),
    ...vars,
  });
}

function renderBillingArticle(lines, { showReferenceNote = true } = {}) {
  const articleLines = lines.filter(Boolean);

  if (showReferenceNote) {
    articleLines.push(buildBillingText('仅供参考，以实际扣费为准'));
  }

  return (
    <article>
      {articleLines.map((line, index) => (
        <p key={index}>{line}</p>
      ))}
    </article>
  );
}

// Shared core for simple price rendering (used by OpenAI-like and Claude-like variants)
function renderPriceSimpleCore({
  logCurrencyRate,
  modelRatio,
  modelPrice = -1,
  groupRatio,
  user_group_ratio,
  cacheTokens = 0,
  cacheRatio = 1.0,
  cacheCreationTokens = 0,
  cacheCreationRatio = 1.0,
  cacheCreationTokens5m = 0,
  cacheCreationRatio5m = 1.0,
  cacheCreationTokens1h = 0,
  cacheCreationRatio1h = 1.0,
  image = false,
  imageRatio = 1.0,
  isSystemPromptOverride = false,
  timeFactors = null,
  displayMode = 'price',
  outputMode = 'text',
}) {
  const brv = billingRatioView(groupRatio, user_group_ratio, timeFactors);
  const ratioLabel = brv.ratioType;
  // 分时价展示归一（与 renderModelPrice 同口径）：分量价乘各自系数，
  // 算式倍率恒用 final/f_in（常规终值），与分量展示价配平。
  const tfd = brv.tfd;
  const tfs = (c) => (tfd ? tfd.scale(c) : 1);
  const rel = (c) => (tfd ? tfd.scale(c) / tfd.fIn : 1);
  const shownGroupRatio = brv.ratio;
  const finalGroupRatio = brv.ratio;
  const modelPriceEff =
    modelPrice !== -1 ? modelPrice * tfs('per_call') : modelPrice;

  const formatPrice = (amount) =>
    formatCompactDisplayPrice(amount, logCurrencyRate);
  const { symbol, ratePerCny } = getDisplayCurrency(logCurrencyRate);
  const hasSplitCacheCreation =
    cacheCreationTokens5m > 0 || cacheCreationTokens1h > 0;

  const shouldShowLegacyCacheCreation =
    !hasSplitCacheCreation && cacheCreationTokens !== 0;

  const shouldShowCache = cacheTokens !== 0;
  const shouldShowCacheCreation5m =
    hasSplitCacheCreation && cacheCreationTokens5m > 0;
  const shouldShowCacheCreation1h =
    hasSplitCacheCreation && cacheCreationTokens1h > 0;

  if (outputMode === 'segments') {
    const segments = [
      {
        tone: 'primary',
        text: getGroupRatioText(shownGroupRatio, brv.userRatio, brv.ratioType),
      },
    ];

    if (modelPrice !== -1) {
      segments.push({
        tone: 'secondary',
        text: isPriceDisplayMode(displayMode, modelPrice)
          ? i18next.t('模型价格 {{price}}', {
              price: formatPrice(modelPriceEff),
            })
          : i18next.t('按次'),
      });
    } else if (isPriceDisplayMode(displayMode, modelPrice)) {
      segments.push({
        tone: 'secondary',
        text: i18next.t('输入 {{price}} / 1M tokens', {
          price: formatPrice(modelRatio * tfs('input')),
        }),
      });

      if (shouldShowCache) {
        segments.push({
          tone: 'secondary',
          text: i18next.t('缓存命中 {{price}} / 1M tokens', {
            price: formatPrice(modelRatio * cacheRatio * tfs('cache')),
          }),
        });
      }

      if (hasSplitCacheCreation && shouldShowCacheCreation5m) {
        segments.push({
          tone: 'secondary',
          text: i18next.t('5m缓存创建 {{price}} / 1M tokens', {
            price: formatPrice(
              modelRatio * cacheCreationRatio5m * tfs('create_cache'),
            ),
          }),
        });
      }
      if (hasSplitCacheCreation && shouldShowCacheCreation1h) {
        segments.push({
          tone: 'secondary',
          text: i18next.t('1h缓存创建 {{price}} / 1M tokens', {
            price: formatPrice(
              modelRatio * cacheCreationRatio1h * tfs('create_cache'),
            ),
          }),
        });
      }
      if (!hasSplitCacheCreation && shouldShowLegacyCacheCreation) {
        segments.push({
          tone: 'secondary',
          text: i18next.t('缓存创建 {{price}} / 1M tokens', {
            price: formatPrice(
              modelRatio * cacheCreationRatio * tfs('create_cache'),
            ),
          }),
        });
      }

      if (image) {
        segments.push({
          tone: 'secondary',
          text: i18next.t('图片输入 {{price}} / 1M tokens', {
            price: formatPrice(modelRatio * imageRatio * tfs('image')),
          }),
        });
      }
    } else {
      segments.push({
        tone: 'secondary',
        text: i18next.t('模型: {{ratio}}', {
          ratio: modelRatio * tfs('input'),
        }),
      });

      if (shouldShowCache) {
        segments.push({
          tone: 'secondary',
          text: i18next.t('缓存: {{cacheRatio}}', {
            cacheRatio: cacheRatio * rel('cache'),
          }),
        });
      }

      if (hasSplitCacheCreation) {
        if (shouldShowCacheCreation5m && shouldShowCacheCreation1h) {
          segments.push({
            tone: 'secondary',
            text: i18next.t(
              '缓存创建: 5m {{cacheCreationRatio5m}} / 1h {{cacheCreationRatio1h}}',
              {
                cacheCreationRatio5m:
                  cacheCreationRatio5m * rel('create_cache'),
                cacheCreationRatio1h:
                  cacheCreationRatio1h * rel('create_cache'),
              },
            ),
          });
        } else if (shouldShowCacheCreation5m) {
          segments.push({
            tone: 'secondary',
            text: i18next.t('缓存创建: 5m {{cacheCreationRatio5m}}', {
              cacheCreationRatio5m: cacheCreationRatio5m * rel('create_cache'),
            }),
          });
        } else if (shouldShowCacheCreation1h) {
          segments.push({
            tone: 'secondary',
            text: i18next.t('缓存创建: 1h {{cacheCreationRatio1h}}', {
              cacheCreationRatio1h: cacheCreationRatio1h * rel('create_cache'),
            }),
          });
        }
      } else if (shouldShowLegacyCacheCreation) {
        segments.push({
          tone: 'secondary',
          text: i18next.t('缓存创建: {{cacheCreationRatio}}', {
            cacheCreationRatio: cacheCreationRatio * rel('create_cache'),
          }),
        });
      }

      if (image) {
        segments.push({
          tone: 'secondary',
          text: i18next.t('图片输入: {{imageRatio}}', {
            imageRatio: imageRatio * rel('image'),
          }),
        });
      }
    }

    if (isSystemPromptOverride) {
      segments.push({
        tone: 'primary',
        text: i18next.t('系统提示覆盖'),
      });
    }

    return segments;
  }

  if (modelPrice !== -1) {
    if (isPriceDisplayMode(displayMode, modelPrice)) {
      return joinBillingSummary([
        i18next.t('模型价格：{{symbol}}{{price}}', {
          symbol: symbol,
          price: formatBillingDisplayPrice(modelPriceEff, ratePerCny),
        }),
        getGroupRatioText(shownGroupRatio, brv.userRatio, brv.ratioType),
      ]);
    }
    const displayPrice = formatBillingDisplayPrice(modelPriceEff, ratePerCny);
    return i18next.t('价格：{{symbol}}{{price}} * {{ratioType}}：{{ratio}}', {
      symbol: symbol,
      price: displayPrice,
      ratioType: ratioLabel,
      ratio: finalGroupRatio,
    });
  }

  if (isPriceDisplayMode(displayMode, modelPrice)) {
    const parts = [];
    if (modelPrice !== -1) {
      parts.push(
        i18next.t('模型价格 {{price}}', {
          price: formatPrice(modelPriceEff),
        }),
      );
      parts.push(
        getGroupRatioText(shownGroupRatio, brv.userRatio, brv.ratioType),
      );
      return joinBillingSummary(parts);
    }

    parts.push(
      i18next.t('输入 {{price}} / 1M tokens', {
        price: formatPrice(modelRatio * tfs('input')),
      }),
    );

    if (shouldShowCache) {
      parts.push(
        i18next.t('缓存命中 {{price}} / 1M tokens', {
          price: formatPrice(modelRatio * cacheRatio * tfs('cache')),
        }),
      );
    }

    if (hasSplitCacheCreation && shouldShowCacheCreation5m) {
      parts.push(
        i18next.t('5m缓存创建 {{price}} / 1M tokens', {
          price: formatPrice(
            modelRatio * cacheCreationRatio5m * tfs('create_cache'),
          ),
        }),
      );
    }
    if (hasSplitCacheCreation && shouldShowCacheCreation1h) {
      parts.push(
        i18next.t('1h缓存创建 {{price}} / 1M tokens', {
          price: formatPrice(
            modelRatio * cacheCreationRatio1h * tfs('create_cache'),
          ),
        }),
      );
    }
    if (!hasSplitCacheCreation && shouldShowLegacyCacheCreation) {
      parts.push(
        i18next.t('缓存创建 {{price}} / 1M tokens', {
          price: formatPrice(
            modelRatio * cacheCreationRatio * tfs('create_cache'),
          ),
        }),
      );
    }

    if (image) {
      parts.push(
        i18next.t('图片输入 {{price}} / 1M tokens', {
          price: formatPrice(modelRatio * imageRatio * tfs('image')),
        }),
      );
    }

    parts.push(
      getGroupRatioText(shownGroupRatio, brv.userRatio, brv.ratioType),
    );

    let result = joinBillingSummary(parts);
    if (isSystemPromptOverride) {
      result += '\n\r' + i18next.t('系统提示覆盖');
    }
    return result;
  }

  const parts = [];
  // base: model ratio
  parts.push(i18next.t('模型: {{ratio}}'));

  // cache part (label differs when with image)
  if (shouldShowCache) {
    parts.push(i18next.t('缓存: {{cacheRatio}}'));
  }

  if (hasSplitCacheCreation) {
    if (shouldShowCacheCreation5m && shouldShowCacheCreation1h) {
      parts.push(
        i18next.t(
          '缓存创建: 5m {{cacheCreationRatio5m}} / 1h {{cacheCreationRatio1h}}',
        ),
      );
    } else if (shouldShowCacheCreation5m) {
      parts.push(i18next.t('缓存创建: 5m {{cacheCreationRatio5m}}'));
    } else if (shouldShowCacheCreation1h) {
      parts.push(i18next.t('缓存创建: 1h {{cacheCreationRatio1h}}'));
    }
  } else if (shouldShowLegacyCacheCreation) {
    parts.push(i18next.t('缓存创建: {{cacheCreationRatio}}'));
  }

  // image part
  if (image) {
    parts.push(i18next.t('图片输入: {{imageRatio}}'));
  }

  parts.push(`{{ratioType}}: {{groupRatio}}`);

  let result = i18next.t(parts.join(' * '), {
    ratio: modelRatio,
    ratioType: ratioLabel,
    groupRatio: finalGroupRatio,
    cacheRatio: cacheRatio,
    cacheCreationRatio: cacheCreationRatio,
    cacheCreationRatio5m: cacheCreationRatio5m,
    cacheCreationRatio1h: cacheCreationRatio1h,
    imageRatio: imageRatio,
  });

  if (isSystemPromptOverride) {
    result += '\n\r' + i18next.t('系统提示覆盖');
  }

  return result;
}

// 任务型消费日志的「计费过程」。
//
// 任务日志的金额由几套完全不同的口径算出（视频矩阵看 tokens/秒数、按量计费的图片看
// 分量 tokens、按次价看一次调用），所以默认只回显后端写下的那一句 content。但**按量
// 计费的任务**（图片、未配矩阵的旧视频）现在会把实测 tokens 与分量倍率一起写进 other，
// 和同步/文本日志是同一套算式——那就该按同一套渲染：给运营一个能反算金额的算式，
// 而不是一句「图片实测用量：…」。
export function renderTaskBillingProcess(opts, content) {
  const o = opts || {};
  const promptTokens = Number(o.prompt_tokens) || 0;
  const completionTokens = Number(o.completion_tokens) || 0;
  // 判据只看「有没有可算的 token 用量 + 模型倍率」，不看 task_id：
  // model_price === -1（按量计费）时 renderModelPrice 走的就是倍率分支。
  if (Number(o.model_ratio) > 0 && (promptTokens > 0 || completionTokens > 0)) {
    return renderModelPrice(o);
  }
  if (o.task_id != null) {
    return renderBillingArticle([content].filter(Boolean), {
      showReferenceNote: false,
    });
  }
  return renderBillingArticle([
    buildBillingText('任务预扣费（将在任务完成后按实际token重算）'),
  ]);
}

export function renderModelPrice(opts) {
  const displayAmount = (amount, digits) =>
    renderDisplayAmountFromCny(amount, opts.logCurrencyRate, digits);
  const {
    prompt_tokens: inputTokens = 0,
    completion_tokens: completionTokens = 0,
    model_ratio: modelRatio = 0,
    model_price: modelPrice = -1,
    completion_ratio: _completionRatio,
    group_ratio: _groupRatio,
    user_group_ratio,
    cache_tokens: cacheTokens = 0,
    cache_ratio: cacheRatio = 1.0,
    image = false,
    image_ratio: imageRatio = 1.0,
    image_output: imageOutputTokens = 0,
    web_search: webSearch = false,
    web_search_call_count: webSearchCallCount = 0,
    web_search_price: webSearchPrice = 0,
    file_search: fileSearch = false,
    file_search_call_count: fileSearchCallCount = 0,
    file_search_price: fileSearchPrice = 0,
    audio_input_seperate_price: audioInputSeperatePrice = false,
    audio_input_token_count: audioInputTokens = 0,
    audio_input_price: audioInputPrice = 0,
    image_generation_call: imageGenerationCall = false,
    image_generation_call_price: imageGenerationCallPrice = 0,
    displayMode = 'price',
    totalRoundDigits = 9,
  } = opts;
  const brv = billingRatioView(
    _groupRatio,
    user_group_ratio,
    opts.time_factors,
  );
  const ratioLabel = brv.ratioType;
  const groupRatio = brv.ratio;
  const completionRatio = _completionRatio ?? 0;

  // 分时价展示归一：分量价乘各自系数、算式倍率恒用 final/f_in（见 billingRatioView）。
  const tfd = brv.tfd;
  const tfs = (c) => (tfd ? tfd.scale(c) : 1);
  // 按次价是分量价目之一：展示价 = 基础按次价 × per_call 系数。
  const modelPriceEff =
    modelPrice !== -1 ? modelPrice * tfs('per_call') : modelPrice;
  // 各分量展示价（已含自己的时段系数），两个展示分支共用。
  const inputRatioPriceEff = modelRatio * tfs('input');
  const completionRatioPriceEff = modelRatio * completionRatio * tfs('output');
  const cacheRatioPriceEff = modelRatio * cacheRatio * tfs('cache');
  const imageRatioPriceEff = modelRatio * imageRatio * tfs('image');
  const audioInputPriceEff = audioInputPrice * tfs('audio_input');
  const webSearchPriceEff = webSearchPrice * tfs('web_search');
  const fileSearchPriceEff = fileSearchPrice * tfs('file_search');
  const imageGenerationCallPriceEff =
    imageGenerationCallPrice * tfs('image_generation_call');

  const { symbol, ratePerCny } = getDisplayCurrency(opts.logCurrencyRate);

  if (!shouldUseRatioBillingProcess(modelPrice)) {
    if (modelPrice !== -1) {
      return renderBillingArticle([
        buildBillingPriceText('按次：{{symbol}}{{price}}', {
          symbol,
          cnyAmount: modelPriceEff,
          ratePerCny,
        }),
        buildBillingPriceText(
          '按次 {{symbol}}{{price}} * {{ratioType}} {{ratio}} = {{symbol}}{{total}}',
          {
            symbol,
            cnyAmount: modelPriceEff,
            ratePerCny,
            ratioType: ratioLabel,
            ratio: groupRatio,
            amountKey: 'price',
            total: formatBillingDisplayTotal(
              modelPriceEff * groupRatio,
              ratePerCny,
              totalRoundDigits,
            ),
          },
        ),
      ]);
    }

    const inputRatioPrice = inputRatioPriceEff;
    const completionRatioPrice = completionRatioPriceEff;
    const cacheRatioPrice = cacheRatioPriceEff;
    const imageRatioPrice = imageRatioPriceEff;
    const imageActive = image && imageOutputTokens > 0;
    // token 折算按分量拆开：缓存/图片输入各自吃自己的系数，不能再折进
    // input 价——f_c≠f_in 是合法配置，折叠写法会让合计悄悄漂移。
    // image 激活时缓存折扣让位（与原折叠口径一致：缓存 token 按输入价全价计）。
    const baseInputTokens = imageActive
      ? inputTokens - imageOutputTokens - audioInputTokens
      : inputTokens - cacheTokens - audioInputTokens;
    const price =
      (baseInputTokens / 1000000) * inputRatioPrice * groupRatio +
      (imageActive
        ? (imageOutputTokens / 1000000) * imageRatioPrice * groupRatio
        : (cacheTokens / 1000000) * cacheRatioPrice * groupRatio) +
      (audioInputTokens / 1000000) * audioInputPriceEff * groupRatio +
      (completionTokens / 1000000) * completionRatioPrice * groupRatio +
      (webSearchCallCount / 1000) * webSearchPriceEff * groupRatio +
      (fileSearchCallCount / 1000) * fileSearchPriceEff * groupRatio +
      imageGenerationCallPriceEff * groupRatio;

    let inputDesc = '';
    if (image && imageOutputTokens > 0) {
      inputDesc = buildBillingPriceText(
        '(输入 {{nonImageInput}} tokens + 图片输入 {{imageInput}} tokens / 1M tokens * {{symbol}}{{price}}',
        {
          nonImageInput: inputTokens - imageOutputTokens,
          imageInput: imageOutputTokens,
          symbol,
          cnyAmount: inputRatioPrice,
          ratePerCny,
        },
      );
    } else if (cacheTokens > 0) {
      inputDesc = buildBillingText(
        '(输入 {{nonCacheInput}} tokens / 1M tokens * {{symbol}}{{price}} + 缓存命中 {{cacheInput}} tokens / 1M tokens * {{symbol}}{{cachePrice}}',
        {
          nonCacheInput: inputTokens - cacheTokens,
          cacheInput: cacheTokens,
          symbol,
          price: formatBillingDisplayPrice(inputRatioPrice, ratePerCny),
          cachePrice: formatBillingDisplayPrice(cacheRatioPrice, ratePerCny),
        },
      );
    } else if (audioInputSeperatePrice && audioInputTokens > 0) {
      inputDesc = buildBillingText(
        '(输入 {{nonAudioInput}} tokens / 1M tokens * {{symbol}}{{price}} + 音频输入 {{audioInput}} tokens / 1M tokens * {{symbol}}{{audioPrice}}',
        {
          nonAudioInput: inputTokens - audioInputTokens,
          audioInput: audioInputTokens,
          symbol,
          price: formatBillingDisplayPrice(inputRatioPrice, ratePerCny),
          audioPrice: formatBillingDisplayPrice(audioInputPriceEff, ratePerCny),
        },
      );
    } else {
      inputDesc = buildBillingPriceText(
        '(输入 {{input}} tokens / 1M tokens * {{symbol}}{{price}}',
        {
          input: inputTokens,
          symbol,
          cnyAmount: inputRatioPrice,
          ratePerCny,
        },
      );
    }

    const outputDesc = buildBillingText(
      '输出 {{completion}} tokens / 1M tokens * {{symbol}}{{compPrice}}) * {{ratioType}} {{ratio}}',
      {
        completion: completionTokens,
        symbol,
        compPrice: formatBillingDisplayPrice(completionRatioPrice, ratePerCny),
        ratio: groupRatio,
        ratioType: ratioLabel,
      },
    );

    const extraServices = [
      webSearch && webSearchCallCount > 0
        ? buildBillingPriceText(
            ' + Web搜索 {{count}}次 / 1K 次 * {{symbol}}{{price}} * {{ratioType}} {{ratio}}',
            {
              count: webSearchCallCount,
              symbol,
              cnyAmount: webSearchPriceEff,
              ratePerCny,
              ratio: groupRatio,
              ratioType: ratioLabel,
            },
          )
        : '',
      fileSearch && fileSearchCallCount > 0
        ? buildBillingPriceText(
            ' + 文件搜索 {{count}}次 / 1K 次 * {{symbol}}{{price}} * {{ratioType}} {{ratio}}',
            {
              count: fileSearchCallCount,
              symbol,
              cnyAmount: fileSearchPriceEff,
              ratePerCny,
              ratio: groupRatio,
              ratioType: ratioLabel,
            },
          )
        : '',
      imageGenerationCall && imageGenerationCallPrice > 0
        ? buildBillingPriceText(
            ' + 图片生成调用 {{symbol}}{{price}} / 1次 * {{ratioType}} {{ratio}}',
            {
              symbol,
              cnyAmount: imageGenerationCallPriceEff,
              ratePerCny,
              ratio: groupRatio,
              ratioType: ratioLabel,
            },
          )
        : '',
    ].join('');

    const billingLines = [
      buildBillingPriceText(
        '输入价格：{{symbol}}{{price}} / 1M tokens{{audioPrice}}',
        {
          symbol,
          cnyAmount: inputRatioPrice,
          ratePerCny,
          audioPrice: audioInputSeperatePrice
            ? `，${i18next.t('音频输入价格')} ${symbol}${formatBillingDisplayPrice(audioInputPriceEff, ratePerCny)} / 1M tokens`
            : '',
        },
      ),
      buildBillingPriceText('输出价格：{{symbol}}{{total}} / 1M tokens', {
        symbol,
        cnyAmount: completionRatioPrice,
        ratePerCny,
        amountKey: 'total',
      }),
      cacheTokens > 0
        ? buildBillingPriceText(
            '缓存命中价格：{{symbol}}{{total}} / 1M tokens',
            {
              symbol,
              cnyAmount: cacheRatioPrice,
              ratePerCny,
              amountKey: 'total',
            },
          )
        : null,
      image && imageOutputTokens > 0
        ? buildBillingPriceText(
            '图片输入价格：{{symbol}}{{total}} / 1M tokens',
            {
              symbol,
              cnyAmount: imageRatioPrice,
              ratePerCny,
              amountKey: 'total',
            },
          )
        : null,
      webSearch && webSearchCallCount > 0
        ? buildBillingPriceText('Web搜索价格：{{symbol}}{{price}} / 1K 次', {
            symbol,
            cnyAmount: webSearchPriceEff,
            ratePerCny,
          })
        : null,
      fileSearch && fileSearchCallCount > 0
        ? buildBillingPriceText('文件搜索价格：{{symbol}}{{price}} / 1K 次', {
            symbol,
            cnyAmount: fileSearchPriceEff,
            ratePerCny,
          })
        : null,
      imageGenerationCall && imageGenerationCallPrice > 0
        ? buildBillingPriceText('图片生成调用：{{symbol}}{{price}} / 1次', {
            symbol,
            cnyAmount: imageGenerationCallPriceEff,
            ratePerCny,
          })
        : null,
      buildBillingText(
        '{{inputDesc}} + {{outputDesc}}{{extraServices}} = {{symbol}}{{total}}',
        {
          inputDesc,
          outputDesc,
          extraServices,
          symbol,
          total: formatBillingDisplayTotal(price, ratePerCny, totalRoundDigits),
        },
      ),
    ];

    return renderBillingArticle(billingLines);
  }

  if (modelPrice !== -1) {
    const displayPrice = formatBillingDisplayPrice(modelPriceEff, ratePerCny);
    const displayTotal = formatBillingDisplayTotal(
      modelPriceEff * groupRatio,
      ratePerCny,
      totalRoundDigits,
    );
    return i18next.t(
      '按次：{{symbol}}{{price}} * {{ratioType}}：{{ratio}} = {{symbol}}{{total}}',
      {
        symbol: symbol,
        price: displayPrice,
        ratio: groupRatio,
        total: displayTotal,
        ratioType: ratioLabel,
      },
    );
  }

  // 分时价：倍率标签显示「相对 input 的系数」（ScaleComponent 语义），
  // 金额计算用上面的绝对分量价——两者乘积与后端逐位一致。
  const rel = (c) => (tfd ? tfd.scale(c) / tfd.fIn : 1);
  const modelRatioValue = formatRatioValue(modelRatio * tfs('input'));
  const completionRatioValue = formatRatioValue(
    completionRatio * rel('output'),
  );
  const cacheRatioValue = formatRatioValue(cacheRatio * rel('cache'));
  const imageRatioValue = formatRatioValue(imageRatio * rel('image'));
  const inputRatioPrice = inputRatioPriceEff;
  const completionRatioPrice = completionRatioPriceEff;
  const audioRatioValue =
    audioInputSeperatePrice && audioInputPrice > 0
      ? formatRatioValue(audioInputPriceEff / inputRatioPriceEff)
      : null;

  const textInputTokens = Math.max(
    inputTokens - cacheTokens - audioInputTokens,
    0,
  );
  const imageInputTokens =
    image && imageOutputTokens > 0 ? imageOutputTokens : 0;
  const cacheInputTokens = cacheTokens;

  const textInputAmount =
    (textInputTokens / 1000000) * inputRatioPrice * groupRatio;
  const cacheInputAmount =
    (cacheInputTokens / 1000000) *
    inputRatioPrice *
    cacheRatioValue *
    groupRatio;
  const imageInputAmount =
    (imageInputTokens / 1000000) *
    inputRatioPrice *
    imageRatioValue *
    groupRatio;
  const audioInputAmount =
    (audioInputTokens / 1000000) * audioInputPriceEff * groupRatio;
  const completionAmount =
    (completionTokens / 1000000) * completionRatioPrice * groupRatio;
  const webSearchAmount =
    (webSearchCallCount / 1000) * webSearchPriceEff * groupRatio;
  const fileSearchAmount =
    (fileSearchCallCount / 1000) * fileSearchPriceEff * groupRatio;
  const imageGenerationAmount = imageGenerationCallPriceEff * groupRatio;

  const totalAmount =
    textInputAmount +
    cacheInputAmount +
    imageInputAmount +
    audioInputAmount +
    completionAmount +
    webSearchAmount +
    fileSearchAmount +
    imageGenerationAmount;

  return renderBillingArticle([
    [
      buildBillingText('模型倍率 {{modelRatio}}', {
        modelRatio: modelRatioValue,
      }),
      buildBillingText('补全倍率 {{completionRatio}}', {
        completionRatio: completionRatioValue,
      }),
      cacheInputTokens > 0
        ? buildBillingText('缓存命中倍率 {{cacheRatio}}', {
            cacheRatio: cacheRatioValue,
          })
        : null,
      imageInputTokens > 0
        ? buildBillingText('图片倍率 {{imageRatio}}', {
            imageRatio: imageRatioValue,
          })
        : null,
      audioRatioValue !== null
        ? buildBillingText('音频倍率 {{audioRatio}}', {
            audioRatio: audioRatioValue,
          })
        : null,
      buildBillingText('{{ratioType}} {{ratio}}', {
        ratioType: ratioLabel,
        ratio: groupRatio,
      }),
    ]
      .filter(Boolean)
      .join('，'),
    textInputTokens > 0
      ? buildBillingText(
          '普通输入：{{tokens}} / 1M * 模型倍率 {{modelRatio}} * {{ratioType}} {{ratio}} = {{amount}}',
          {
            tokens: textInputTokens,
            modelRatio: modelRatioValue,
            ratioType: ratioLabel,
            ratio: groupRatio,
            amount: displayAmount(textInputAmount),
          },
        )
      : null,
    cacheInputTokens > 0
      ? buildBillingText(
          '缓存命中：{{tokens}} / 1M * 模型倍率 {{modelRatio}} * 缓存命中倍率 {{cacheRatio}} * {{ratioType}} {{ratio}} = {{amount}}',
          {
            tokens: cacheInputTokens,
            modelRatio: modelRatioValue,
            cacheRatio: cacheRatioValue,
            ratioType: ratioLabel,
            ratio: groupRatio,
            amount: displayAmount(cacheInputAmount),
          },
        )
      : null,
    imageInputTokens > 0
      ? buildBillingText(
          '图片输入：{{tokens}} / 1M * 模型倍率 {{modelRatio}} * 图片倍率 {{imageRatio}} * {{ratioType}} {{ratio}} = {{amount}}',
          {
            tokens: imageInputTokens,
            modelRatio: modelRatioValue,
            imageRatio: imageRatioValue,
            ratioType: ratioLabel,
            ratio: groupRatio,
            amount: displayAmount(imageInputAmount),
          },
        )
      : null,
    audioInputTokens > 0 && audioRatioValue !== null
      ? buildBillingText(
          '音频输入：{{tokens}} / 1M * 模型倍率 {{modelRatio}} * 音频倍率 {{audioRatio}} * {{ratioType}} {{ratio}} = {{amount}}',
          {
            tokens: audioInputTokens,
            modelRatio: modelRatioValue,
            audioRatio: audioRatioValue,
            ratioType: ratioLabel,
            ratio: groupRatio,
            amount: displayAmount(audioInputAmount),
          },
        )
      : null,
    buildBillingText(
      '输出：{{tokens}} / 1M * 模型倍率 {{modelRatio}} * 补全倍率 {{completionRatio}} * {{ratioType}} {{ratio}} = {{amount}}',
      {
        tokens: completionTokens,
        modelRatio: modelRatioValue,
        completionRatio: completionRatioValue,
        ratioType: ratioLabel,
        ratio: groupRatio,
        amount: displayAmount(completionAmount),
      },
    ),
    webSearch && webSearchCallCount > 0
      ? buildBillingText(
          'Web 搜索：{{count}} / 1K * 单价 {{price}} * {{ratioType}} {{ratio}} = {{amount}}',
          {
            count: webSearchCallCount,
            price: displayAmount(webSearchPrice),
            ratioType: ratioLabel,
            ratio: groupRatio,
            amount: displayAmount(webSearchAmount),
          },
        )
      : null,
    fileSearch && fileSearchCallCount > 0
      ? buildBillingText(
          '文件搜索：{{count}} / 1K * 单价 {{price}} * {{ratioType}} {{ratio}} = {{amount}}',
          {
            count: fileSearchCallCount,
            price: displayAmount(fileSearchPrice),
            ratioType: ratioLabel,
            ratio: groupRatio,
            amount: displayAmount(fileSearchAmount),
          },
        )
      : null,
    imageGenerationCall && imageGenerationCallPrice > 0
      ? buildBillingText(
          '图片生成：1 次 * 单价 {{price}} * {{ratioType}} {{ratio}} = {{amount}}',
          {
            price: displayAmount(imageGenerationCallPrice),
            ratioType: ratioLabel,
            ratio: groupRatio,
            amount: displayAmount(imageGenerationAmount),
          },
        )
      : null,
    buildBillingText('合计：{{total}}', {
      total: displayAmount(totalAmount, totalRoundDigits),
    }),
  ]);
}

export function renderLogContent(opts) {
  const {
    model_ratio: modelRatio,
    completion_ratio: completionRatio,
    model_price: modelPrice = -1,
    group_ratio: groupRatio,
    user_group_ratio,
    cache_ratio: cacheRatio = 1.0,
    image = false,
    image_ratio: imageRatio = 1.0,
    web_search: webSearch = false,
    web_search_call_count: webSearchCallCount = 0,
    file_search: fileSearch = false,
    file_search_call_count: fileSearchCallCount = 0,
    displayMode = 'price',
  } = opts;
  const brv = billingRatioView(groupRatio, user_group_ratio, opts.time_factors);
  const ratioLabel = brv.ratioType;

  // 分时价展示归一（与 renderModelPrice 同口径）：分量价乘各自系数，
  // 算式倍率恒用 final/f_in（常规终值）。
  const tfd = brv.tfd;
  const tfs = (c) => (tfd ? tfd.scale(c) : 1);
  const rel = (c) => (tfd ? tfd.scale(c) / tfd.fIn : 1);
  const shownRatio = brv.ratio;
  const shownGroupRatio = brv.ratio;
  const modelPriceEff =
    modelPrice !== -1 ? modelPrice * tfs('per_call') : modelPrice;

  // 获取货币配置
  const { symbol, ratePerCny } = getDisplayCurrency(opts.logCurrencyRate);

  if (isPriceDisplayMode(displayMode, modelPrice)) {
    if (modelPrice !== -1) {
      return joinBillingSummary([
        i18next.t('模型价格 {{symbol}}{{price}} / 次', {
          symbol,
          price: formatBillingDisplayPrice(modelPriceEff, ratePerCny),
        }),
        getGroupRatioText(shownGroupRatio, brv.userRatio, brv.ratioType),
      ]);
    }

    const parts = [
      i18next.t('输入价格 {{symbol}}{{price}} / 1M tokens', {
        symbol,
        price: formatBillingDisplayPrice(modelRatio * tfs('input'), ratePerCny),
      }),
      i18next.t('输出价格 {{symbol}}{{price}} / 1M tokens', {
        symbol,
        price: formatBillingDisplayPrice(
          modelRatio * completionRatio * tfs('output'),
          ratePerCny,
        ),
      }),
    ];
    appendPricePart(
      parts,
      cacheRatio !== 1.0,
      '缓存命中价格 {{symbol}}{{price}} / 1M tokens',
      {
        symbol,
        price: formatBillingDisplayPrice(
          modelRatio * cacheRatio * tfs('cache'),
          ratePerCny,
        ),
      },
    );
    appendPricePart(
      parts,
      image,
      '图片输入价格 {{symbol}}{{price}} / 1M tokens',
      {
        symbol,
        price: formatBillingDisplayPrice(
          modelRatio * imageRatio * tfs('image'),
          ratePerCny,
        ),
      },
    );
    appendPricePart(
      parts,
      webSearch,
      'Web 搜索调用 {{webSearchCallCount}} 次',
      {
        webSearchCallCount,
      },
    );
    appendPricePart(
      parts,
      fileSearch,
      '文件搜索调用 {{fileSearchCallCount}} 次',
      {
        fileSearchCallCount,
      },
    );
    parts.push(
      getGroupRatioText(shownGroupRatio, brv.userRatio, brv.ratioType),
    );
    return joinBillingSummary(parts);
  }

  if (modelPrice !== -1) {
    return i18next.t('模型价格 {{symbol}}{{price}}，{{ratioType}} {{ratio}}', {
      symbol: symbol,
      price: formatBillingDisplayPrice(modelPriceEff, ratePerCny),
      ratioType: ratioLabel,
      ratio: shownRatio,
    });
  } else {
    if (image) {
      return i18next.t(
        '模型倍率 {{modelRatio}}，缓存命中倍率 {{cacheRatio}}，输出倍率 {{completionRatio}}，图片输入倍率 {{imageRatio}}，{{ratioType}} {{ratio}}',
        {
          modelRatio: modelRatio * tfs('input'),
          cacheRatio: cacheRatio * rel('cache'),
          completionRatio: completionRatio * rel('output'),
          imageRatio: imageRatio * rel('image'),
          ratioType: ratioLabel,
          ratio: shownRatio,
        },
      );
    } else if (webSearch) {
      return i18next.t(
        '模型倍率 {{modelRatio}}，缓存命中倍率 {{cacheRatio}}，输出倍率 {{completionRatio}}，{{ratioType}} {{ratio}}，Web 搜索调用 {{webSearchCallCount}} 次',
        {
          modelRatio: modelRatio * tfs('input'),
          cacheRatio: cacheRatio * rel('cache'),
          completionRatio: completionRatio * rel('output'),
          ratioType: ratioLabel,
          ratio: shownRatio,
          webSearchCallCount,
        },
      );
    } else {
      return i18next.t(
        '模型倍率 {{modelRatio}}，缓存命中倍率 {{cacheRatio}}，输出倍率 {{completionRatio}}，{{ratioType}} {{ratio}}',
        {
          modelRatio: modelRatio * tfs('input'),
          cacheRatio: cacheRatio * rel('cache'),
          completionRatio: completionRatio * rel('output'),
          ratioType: ratioLabel,
          ratio: shownRatio,
        },
      );
    }
  }
}

// 历史日志里冻结的**美元口径**定价字段（设计文档 §2.6 / §6.2）。
// 新数据带 price_unit: 'cny'，这些字段本身就已经是人民币。
const LEGACY_USD_PRICE_KEYS = [
  'model_price',
  'web_search_price',
  'file_search_price',
  'audio_input_price',
  'image_generation_call_price',
  'video_unit_price',
  'base_amount',
];

/**
 * 日志定价字段的口径统一：把历史（美元口径）日志换算成人民币后再交给渲染函数，
 * 渲染函数只处理人民币一种口径（F2）。
 *
 * 没有 `price_unit: 'cny'` 标记的都是历史数据，**包含 V0 与 V1 两代**：V1 那次改造
 * 只细化了 quota 单位，没有改比率语义，所以 V1 期日志的 `model_ratio` 仍是
 * 「× 2 后为 $/百万 tokens」，各 `*_price` / `video_unit_price` 仍是美元。
 * 不能把 V1 期当成「已经是人民币」。
 *
 * 换算只能用**当前**汇率（日志里没有冻结当时的汇率）。这与线上行为一致：自 V1 起
 * 汇率一直是 7.3。花费列（`logs.quota`）不受汇率影响，改汇率只会让历史日志计费过程
 * 里的人民币单价跟着变。
 *
 * @param {object} other - 日志 other 字段（`getLogOther()` 的产物）
 * @returns {object} 人民币口径的字段及计费合计舍入精度
 */
export function normalizeLogPricing(other) {
  if (!other || typeof other !== 'object' || Array.isArray(other)) {
    return other;
  }
  if (other.price_unit === 'cny') {
    other.totalRoundDigits = 9;
    const recordedRate = getRecordedLogRate(other);
    if (recordedRate != null) other.logCurrencyRate = recordedRate;
    return other;
  }

  const recordedRate = getRecordedLogRate(other);
  const rate = recordedRate ?? LEGACY_LOG_SOURCE_RATE;
  const next = {
    ...other,
    totalRoundDigits: 6,
    logCurrencyRate: rate,
    estimatedLegacyFX: recordedRate == null,
  };

  // 倍率：1 = $2/百万 tokens → ¥/百万 tokens
  const ratio = Number(other.model_ratio);
  if (Number.isFinite(ratio) && ratio !== 0) {
    next.model_ratio = ratio * 2 * rate;
  }

  // 绝对价格字段：美元 → 人民币。`-1` 是「未配置按次价」的哨兵（走倍率计费的判据）、
  // 0 是免费，都不能乘汇率。
  LEGACY_USD_PRICE_KEYS.forEach((key) => {
    if (!(key in next)) return;
    const num = Number(next[key]);
    if (!Number.isFinite(num) || num <= 0) return;
    const isTool =
      key === 'web_search_price' ||
      key === 'file_search_price' ||
      key === 'image_generation_call_price' ||
      key === 'audio_input_price';
    const toolRate = Number(other.tool_source_rate);
    next[key] =
      num *
      (isTool && Number.isFinite(toolRate) && toolRate > 0 ? toolRate : rate);
  });

  // 分段表达式：v1 的系数是 $/百万 tokens，v2 才是 ¥/百万 tokens。渲染端只处理
  // 人民币，这里把「该乘多少」算好交给它（v1 之外恒为 1，等于没有这一项）。
  if (next.expr_b64) {
    try {
      next.expr_price_scale = getExprPriceScale(
        decodeFromBase64(next.expr_b64),
        Number(next.expr_fx) > 0 ? Number(next.expr_fx) : rate,
      );
    } catch (e) {
      next.expr_price_scale = 1;
    }
  }

  return next;
}

// fx 的判定与「按项取系数」统一由 helpers/billingExprTerms 提供：
// 展示与录入必须同一个口径，否则会出现"编辑器缩放了、广场没缩放"。
export { exprUsesFX, parseTiersFromExpr };

/** 表达式系数 → 展示用的人民币单价倍数（整条同口径时使用）。 */
export function exprFXMultiplier(exprStr, fx) {
  if (!exprUsesFX(exprStr)) return 1;
  const rate = Number(fx);
  return Number.isFinite(rate) && rate > 0 ? rate : 0;
}

export const decodeFromBase64 = (base64) => {
  if (!base64) return '';

  const binaryString =
    typeof window !== 'undefined'
      ? window.atob(base64)
      : Buffer.from(base64, 'base64').toString('binary');
  const bytes = new Uint8Array(binaryString.length);

  for (let i = 0; i < binaryString.length; i++) {
    bytes[i] = binaryString.charCodeAt(i);
  }

  if (typeof TextDecoder !== 'undefined') {
    return new TextDecoder().decode(bytes);
  }

  return decodeURIComponent(
    Array.prototype.map
      .call(bytes, (byte) => '%' + byte.toString(16).padStart(2, '0'))
      .join(''),
  );
};

export const normalizeLabel = (label) => {
  if (!label) return '';
  return label
    .replace(/<[=＝]?|≤|＜[=＝]?/g, '<')
    .replace(/>[=＝]?|≥|＞[=＝]?/g, '>')
    .replace(/\s+/g, '')
    .toLowerCase();
};

export function getUsageLogFXLines(pricing, t) {
  const lines = [];
  if (pricing.rate) {
    lines.push(t('换算汇率：1 USD = {{rate}} CNY', { rate: pricing.rate }));
  }
  if (pricing.tool_rate && pricing.tool_rate !== pricing.rate) {
    lines.push(
      t('工具换算汇率：1 USD = {{rate}} CNY', { rate: pricing.tool_rate }),
    );
  }
  return lines;
}

export function renderUsageLogCatalog(pricing, t) {
  return renderBillingArticle([
    ...(pricing.catalog ?? []),
    ...getUsageLogFXLines(pricing, t),
  ]);
}

export function renderLoggedToolFX(opts) {
  const lines = [];
  const validRate = (rate) => Number.isFinite(rate) && rate > 0;
  const unitPrice = (label, cny, rate, unit) =>
    buildBillingText('{{label}}：${{usd}} → ¥{{cny}} / {{unit}}', {
      label: i18next.t(label),
      usd: formatBillingDisplayPrice(cny / rate, 1, 9),
      cny: formatBillingDisplayPrice(cny, 1, 9),
      unit: i18next.t(unit),
    });
  if (opts.price_unit === 'cny') {
    const toolRate = opts.tool_source_rate;
    if (validRate(toolRate) && Array.isArray(opts.usd_tool_price_fields)) {
      const tools = [
        ['web_search_price', 'Web搜索单价', '1K 次'],
        ['file_search_price', '文件搜索单价', '1K 次'],
        ['audio_input_price', '音频输入单价', '1M tokens'],
        ['image_generation_call_price', '图片生成调用单价', '次'],
      ]
        .filter(
          ([key]) =>
            opts.usd_tool_price_fields.includes(key) &&
            Number.isFinite(opts[key]) &&
            opts[key] >= 0,
        )
        .map(([key, label, unit]) =>
          unitPrice(label, opts[key], toolRate, unit),
        );
      if (tools.length > 0) {
        lines.push(
          buildBillingText('工具本次换算：1 USD = {{rate}} CNY', {
            rate: toolRate,
          }),
          ...tools,
        );
      }
    }
  }
  return lines.length > 0 ? (
    <div className='mt-2 break-all'>
      {lines.map((line) => (
        <p key={line}>{line}</p>
      ))}
    </div>
  ) : null;
}

export function renderTieredModelPrice(opts) {
  const {
    prompt_tokens: inputTokens = 0,
    completion_tokens: completionTokens = 0,
    expr_b64: exprB64,
    matched_tier: matchedTier,
    group_ratio: groupRatio,
    cache_tokens: cacheTokens = 0,
    cache_creation_tokens: cacheCreationTokens = 0,
    cache_creation_tokens_5m: cacheCreationTokens5m = 0,
    cache_creation_tokens_1h: cacheCreationTokens1h = 0,
    // normalizeLogPricing 算好的系数口径：v1 表达式是美元口径，得先乘汇率才是人民币。
    expr_price_scale: exprPriceScale = 1,
    // 表达式引用 fx 时，日志里记下的当时汇率（后端 other.expr_fx）。
    expr_fx: exprFX = 0,
  } = opts;
  let exprStr = '';
  try {
    exprStr = decodeFromBase64(exprB64);
  } catch {
    /* ignore */
  }
  const tiers = parseTiersFromExpr(exprStr, exprFX);
  if (tiers.length === 0) {
    return i18next.t('阶梯计费（表达式解析失败）');
  }

  const tier = tiers.find((t) => {
    const l1 = normalizeLabel(t.label);
    const l2 = normalizeLabel(matchedTier);
    return l1 === l2 && l1 !== '';
  });

  if (!tier) {
    if (tiers.some((item) => item.indivisible)) {
      return i18next.t('阶梯计费（单价不可拆分）');
    }
    return i18next.t('阶梯计费（未匹配到对应阶梯）');
  }
  const { symbol, ratePerCny } = getDisplayCurrency(opts.logCurrencyRate);
  const gr = groupRatio || 1;
  const scale = Number(exprPriceScale) > 0 ? Number(exprPriceScale) : 1;

  const hasAnyCacheTokens =
    cacheTokens > 0 ||
    cacheCreationTokens > 0 ||
    cacheCreationTokens5m > 0 ||
    cacheCreationTokens1h > 0 ||
    Number(opts.cache_storage_token_hours) > 0;

  const priceLines = BILLING_PRICING_VARS.filter(
    (v) => v.group !== 'cache' || hasAnyCacheTokens,
  ).map((v) => [v.field, v.label]);

  const lines = [
    buildBillingText('命中档位：{{tier}}', {
      tier: arkBillingTierLabel(matchedTier || tier.label),
    }),
    ...(tier.indivisible ? [i18next.t('单价不可拆分')] : []),
    ...priceLines
      .filter(([field]) => tier[field] > 0)
      .map(([field, label]) =>
        buildBillingPriceText(
          `${label}：{{symbol}}{{price}} ${field === 'cacheStoragePrice' ? '/ M tokens/小时' : '/ 1M tokens'}`,
          {
            symbol,
            cnyAmount: tier[field] * scale,
            ratePerCny,
          },
        ),
      ),
  ];

  return renderBillingArticle(lines);
}

export function renderTieredModelPriceSimple(opts) {
  const {
    expr_b64: exprB64,
    matched_tier: matchedTier,
    group_ratio: groupRatio,
    user_group_ratio,
    cache_tokens: cacheTokens = 0,
    cache_creation_tokens_5m: cacheCreationTokens5m = 0,
    cache_creation_tokens_1h: cacheCreationTokens1h = 0,
    cache_creation_tokens: cacheCreationTokens = 0,
    displayMode = 'price',
    outputMode = 'segments',
    // 同 renderTieredModelPrice：v1 表达式是美元口径，系数先乘汇率
    expr_price_scale: exprPriceScale = 1,
    // 表达式引用 fx 时，日志里记下的当时汇率（后端 other.expr_fx）。
    expr_fx: exprFX = 0,
  } = opts;
  let exprStr = '';
  try {
    exprStr = decodeFromBase64(exprB64);
  } catch {
    /* ignore */
  }
  const tiers = parseTiersFromExpr(exprStr, exprFX);
  const tier = tiers.find((t) => {
    const l1 = normalizeLabel(t.label);
    const l2 = normalizeLabel(matchedTier);
    return l1 === l2 && l1 !== '';
  });
  const priceScale = Number(exprPriceScale) > 0 ? Number(exprPriceScale) : 1;

  if (outputMode === 'segments') {
    const segments = [
      {
        tone: 'primary',
        text: getGroupRatioText(groupRatio, user_group_ratio),
      },
    ];

    if (
      tier?.indivisible ||
      (!tier && tiers.some((item) => item.indivisible))
    ) {
      segments.push({ tone: 'secondary', text: i18next.t('单价不可拆分') });
    } else if (!tier) {
      segments.push({
        tone: 'secondary',
        text:
          tiers.length === 0
            ? i18next.t('阶梯计费（表达式解析失败）')
            : i18next.t('阶梯计费（未匹配到对应阶梯）'),
      });
    } else if (isPriceDisplayMode(displayMode)) {
      const hasAnyCacheTokens =
        cacheTokens > 0 ||
        cacheCreationTokens > 0 ||
        cacheCreationTokens5m > 0 ||
        cacheCreationTokens1h > 0 ||
        Number(opts.cache_storage_token_hours) > 0;
      const priceSegments = BILLING_PRICING_VARS.filter(
        (v) => v.group !== 'cache' || hasAnyCacheTokens,
      ).map((v) => [v.field, v.shortLabel]);
      for (const [field, label] of priceSegments) {
        if (tier[field] > 0) {
          segments.push({
            tone: 'secondary',
            text: i18next.t(
              field === 'cacheStoragePrice'
                ? '{{label}} {{price}} / M tokens/小时'
                : '{{label}} {{price}} / 1M tokens',
              {
                label: i18next.t(label),
              price: formatCompactDisplayPrice(
                tier[field] * priceScale,
                opts.logCurrencyRate,
              ),
            }),
          });
        }
      }
    }

    return segments;
  }

  return [];
}

function videoWebSearchSurcharge(opts, ratio) {
  const count = Number(opts?.ark_video_web_search_count) || 0;
  const pricePerThousand = Number(opts?.ark_video_web_search_price);
  if (count <= 0 || !Number.isFinite(pricePerThousand) || pricePerThousand < 0) {
    return null;
  }
  const unitPrice = pricePerThousand / 1000;
  return {
    count,
    unitPrice,
    amount: count * unitPrice * ratio,
  };
}

function videoWebSearchSurchargeText(surcharge, ratio, logCurrencyRate) {
  if (!surcharge) return '';
  const unit = formatCompactDisplayPrice(
    surcharge.unitPrice,
    logCurrencyRate,
  );
  const base = `视频联网搜索 ${surcharge.count} 次 × ${unit}`;
  return ratio === 1 ? base : `${base} × ${formatRatioValue(ratio, 4)}`;
}

function formatVideoMatrixAmount(amount, ratePerCny, totalRoundDigits, symbol) {
  return `${symbol}${formatCompactAmount(
    roundToDisplay(amount * ratePerCny, totalRoundDigits),
  )}`;
}

function appendVideoWebSearchToFormula({
  formula,
  baseAmount,
  opts,
  ratio,
  ratePerCny,
  totalRoundDigits,
  symbol,
}) {
  const surcharge = videoWebSearchSurcharge(opts, ratio);
  if (!formula || !surcharge) return formula;
  const total =
    roundToDisplay(baseAmount, totalRoundDigits) +
    roundToDisplay(surcharge.amount, totalRoundDigits);
  return `${formula} + ${videoWebSearchSurchargeText(
    surcharge,
    ratio,
    opts.logCurrencyRate,
  )} = ${formatVideoMatrixAmount(
    total,
    ratePerCny,
    totalRoundDigits,
    symbol,
  )}`;
}

// 视频计费矩阵（docs/video-billing-matrix-design.md）的计费过程展示。
//
// 必须单独渲染：这类任务的实际公式是 tokens ÷ 1M × 单价 × 分组倍率，
// 而 renderModelPriceSimple 只会展示 model_ratio —— 那个倍率只参与预扣、
// 没有参与最终扣费，照它展示等于给运营一个反算不出金额的数字。
export function renderVideoMatrixPriceSimple(opts) {
  const {
    video_price_mode: mode,
    video_unit_price: unitPrice = 0,
    video_resolution: resolution,
    video_has_input: hasVideoInput = false,
    video_seconds: seconds,
    group_ratio: groupRatio,
    user_group_ratio,
    completion_tokens: tokens = 0,
    totalRoundDigits = 9,
  } = opts;

  // 三种模式：token 看「是否含视频输入」，per_call / per_second 都看时长。
  // 用 mode === 'per_call' 一个布尔切的话，per_second 会落进 token 分支，
  // 显示「输入不含视频」而不是时长——而时长正是它的计价乘数。
  const isTokenMode = mode === 'token';
  const dimension = [
    resolution,
    isTokenMode
      ? hasVideoInput
        ? i18next.t('输入包含视频')
        : i18next.t('输入不含视频')
      : seconds && i18next.t('{{seconds}} 秒', { seconds }),
  ]
    .filter(Boolean)
    .join(' · ');

  const { ratio: effectiveGroupRatio } = getEffectiveRatio(
    groupRatio,
    user_group_ratio,
  );

  // 完整算式。对账的核心诉求是逐项与供应商明细对上——只给一个金额，
  // 运营没法判断是 token 数不同还是单价取错了档。
  // tokens 由结算日志的 completion_tokens 带来（见 RecordTaskBillingLogParams）。
  let formula = null;
  if (mode === 'per_second' && seconds > 0) {
    const { symbol, ratePerCny } = getDisplayCurrency(opts.logCurrencyRate);
    const rawRatio = Number(effectiveGroupRatio);
    const ratio = Number.isFinite(rawRatio) && rawRatio >= 0 ? rawRatio : 1;
    const amount = unitPrice * seconds * ratio;
    formula = i18next.t(
      '{{price}} / 秒 × {{seconds}} 秒 × {{ratio}} = {{amount}}',
      {
        price: formatCompactDisplayPrice(unitPrice, opts.logCurrencyRate),
        seconds,
        ratio: formatRatioValue(ratio, 4),
        amount: `${symbol}${formatCompactAmount(
          roundToDisplay(amount * ratePerCny, totalRoundDigits),
        )}`,
      },
    );
  } else if (isTokenMode && tokens > 0) {
    const { symbol, ratePerCny } = getDisplayCurrency(opts.logCurrencyRate);
    // 0 是合法倍率（免费分组），不能用 `|| 1` 兜底——那会让免费任务的算式算出全价。
    const rawRatio = Number(effectiveGroupRatio);
    const ratio = Number.isFinite(rawRatio) && rawRatio >= 0 ? rawRatio : 1;
    const amount = (tokens / 1e6) * unitPrice * ratio;
    formula = i18next.t(
      '{{tokens}} × {{price}} / 1M tokens × {{ratio}} = {{amount}}',
      {
        tokens: Number(tokens).toLocaleString(),
        price: formatCompactDisplayPrice(unitPrice, opts.logCurrencyRate),
        ratio: formatRatioValue(ratio, 4),
        amount: `${symbol}${formatCompactAmount(
          roundToDisplay(amount * ratePerCny, totalRoundDigits),
        )}`,
      },
    );
  }

  if (formula) {
    const { symbol, ratePerCny } = getDisplayCurrency(opts.logCurrencyRate);
    const rawRatio = Number(effectiveGroupRatio);
    const ratio = Number.isFinite(rawRatio) && rawRatio >= 0 ? rawRatio : 1;
    const baseAmount =
      mode === 'per_second' && seconds > 0
        ? unitPrice * seconds * ratio
        : isTokenMode && tokens > 0
          ? (tokens / 1e6) * unitPrice * ratio
          : 0;
    formula = appendVideoWebSearchToFormula({
      formula,
      baseAmount,
      opts,
      ratio,
      ratePerCny,
      totalRoundDigits,
      symbol,
    });
  }

  return [
    { tone: 'primary', text: getGroupRatioText(groupRatio, user_group_ratio) },
    dimension ? { tone: 'primary', text: dimension } : null,
    {
      tone: 'secondary',
      text: isTokenMode
        ? i18next.t('视频按量 {{price}} / 1M tokens', {
            price: formatCompactDisplayPrice(unitPrice, opts.logCurrencyRate),
          })
        : mode === 'per_second'
          ? i18next.t('视频按秒 {{price}} / 秒', {
              price: formatCompactDisplayPrice(unitPrice, opts.logCurrencyRate),
            })
          : i18next.t('视频按次 {{price}}', {
              price: formatCompactDisplayPrice(unitPrice, opts.logCurrencyRate),
            }),
    },
    formula ? { tone: 'secondary', text: formula } : null,
  ].filter(Boolean);
}

// 视频计费矩阵的展开行（使用日志点开后那张 key-value 表）。
//
// 字段刻意逐条对着供应商账单排：令牌数、单价、分辨率、参考视频、分组倍率、计费过程。
// 对账时人是拿两张表并排看的，字段名和顺序一致才能一眼扫完；顺序不同就得来回找。
//
// 同时**替换掉**通用的「日志详情 / 计费过程」两行。那两行按
// `输入价格 = model_ratio`（¥/百万 tokens）展示，而 model_ratio 在这条路上只是预扣锚点、
// 没参与最终扣费（实测显示 ¥51，实收单价 ¥46）；输出价格更是因为没有 completion_ratio
// 直接算出 ¥NaN。给一个反算不出金额的数字，比不给更糟。
export function buildVideoMatrixDetailRows(opts, showPrices = true) {
  const {
    video_price_mode: mode,
    video_unit_price: unitPrice = 0,
    video_resolution: resolution,
    video_has_input: hasVideoInput = false,
    video_seconds: seconds,
    group_ratio: groupRatio,
    user_group_ratio,
    completion_tokens: tokens = 0,
    group_name: groupName,
    totalRoundDigits = 9,
  } = opts;
  if (!mode) return [];

  // 同 renderVideoMatrixPriceSimple：三种模式，不能用一个布尔切。
  // per_second 与 per_call 同属「提交时定死终价」，差别只在单价的单位与算式。
  const isTokenMode = mode === 'token';
  const isPerSecond = mode === 'per_second';
  const { symbol, ratePerCny } = getDisplayCurrency(opts.logCurrencyRate);
  const { ratio: effectiveRatio, label: ratioLabel } = getEffectiveRatio(
    groupRatio,
    user_group_ratio,
  );
  // 0 是合法倍率（免费分组），不能用 `|| 1` 兜底——那会让免费任务算出全价。
  const rawRatio = Number(effectiveRatio);
  const ratio = Number.isFinite(rawRatio) && rawRatio >= 0 ? rawRatio : 1;
  const unitText = isTokenMode
    ? '1M Tokens'
    : isPerSecond
      ? i18next.t('秒')
      : i18next.t('次');
  // 单价固定 4 位：供应商账单就是 ¥46.0000 这个精度，对账时逐位比。
  const unitDisplay = `${symbol}${(Number(unitPrice) * ratePerCny).toFixed(4)} / ${unitText}`;

  const rows = [];
  rows.push({
    key: i18next.t('计价方式'),
    value: isTokenMode
      ? i18next.t('按上游返回的 token 用量')
      : isPerSecond
        ? i18next.t('按秒计价（单价 × 时长）')
        : i18next.t('按次固定价'),
  });
  if (isTokenMode && tokens > 0) {
    rows.push({
      key: i18next.t('计费 Tokens'),
      value: Number(tokens).toLocaleString(),
    });
  }
  if (showPrices) rows.push({ key: i18next.t('单价'), value: unitDisplay });
  if (resolution) {
    rows.push({ key: i18next.t('分辨率'), value: resolution });
  }
  if (isTokenMode) {
    rows.push({
      key: i18next.t('参考视频'),
      value: hasVideoInput ? i18next.t('是') : i18next.t('否'),
    });
  } else if (seconds > 0) {
    // per_call 与 per_second 都按时长展示；后者时长还是计价乘数，缺了算式对不上
    rows.push({
      key: i18next.t('时长'),
      value: i18next.t('{{seconds}} 秒', { seconds }),
    });
  }
  rows.push({
    key: ratioLabel,
    value: groupName
      ? `${groupName} (${formatRatioValue(ratio, 4)}x)`
      : `${formatRatioValue(ratio, 4)}x`,
  });
  if (!showPrices) return rows;

  if (isPerSecond && seconds > 0) {
    const amount = Number(unitPrice) * seconds * ratio;
    rows.push({
      key: i18next.t('计费过程'),
      value: `${symbol}${formatBillingDisplayPrice(unitPrice, ratePerCny, 4)} / ${i18next.t('秒')} × ${seconds} × ${formatRatioValue(ratio, 4)} = ${symbol}${formatCompactAmount(amount * ratePerCny, totalRoundDigits)}`,
    });
  } else if (isTokenMode && tokens > 0) {
    const amount = (tokens / 1e6) * Number(unitPrice) * ratio;
    rows.push({
      key: i18next.t('计费过程'),
      value: `${Number(tokens).toLocaleString()} × ${symbol}${formatBillingDisplayPrice(unitPrice, ratePerCny, 4)} / 1M Tokens × ${formatRatioValue(ratio, 4)} = ${symbol}${formatCompactAmount(amount * ratePerCny, totalRoundDigits)}`,
    });
  } else if (!isTokenMode && !isPerSecond) {
    const amount = Number(unitPrice) * ratio;
    rows.push({
      key: i18next.t('计费过程'),
      value: `${symbol}${formatBillingDisplayPrice(unitPrice, ratePerCny, 4)} / ${i18next.t('次')} × ${formatRatioValue(ratio, 4)} = ${symbol}${formatCompactAmount(amount * ratePerCny, totalRoundDigits)}`,
    });
  }

  const surcharge = videoWebSearchSurcharge(opts, ratio);
  if (surcharge) {
    const processRow = rows.find(
      (row) => row.key === i18next.t('计费过程') && String(row.value).includes(' = '),
    );
    if (processRow) {
      let baseAmount = 0;
      if (isPerSecond && seconds > 0) {
        baseAmount = Number(unitPrice) * seconds * ratio;
      } else if (isTokenMode && tokens > 0) {
        baseAmount = (tokens / 1e6) * Number(unitPrice) * ratio;
      } else if (!isTokenMode && !isPerSecond) {
        baseAmount = Number(unitPrice) * ratio;
      }
      processRow.value = appendVideoWebSearchToFormula({
        formula: processRow.value,
        baseAmount,
        opts,
        ratio,
        ratePerCny,
        totalRoundDigits,
        symbol,
      });
    }
  }

  return rows;
}

export function renderModelPriceSimple(opts) {
  const {
    model_ratio: modelRatio,
    model_price: modelPrice = -1,
    group_ratio: groupRatio,
    user_group_ratio,
    cache_tokens: cacheTokens = 0,
    cache_ratio: cacheRatio = 1.0,
    cache_creation_tokens: cacheCreationTokens = 0,
    cache_creation_ratio: cacheCreationRatio = 1.0,
    cache_creation_tokens_5m: cacheCreationTokens5m = 0,
    cache_creation_ratio_5m: cacheCreationRatio5m = 1.0,
    cache_creation_tokens_1h: cacheCreationTokens1h = 0,
    cache_creation_ratio_1h: cacheCreationRatio1h = 1.0,
    image = false,
    image_ratio: imageRatio = 1.0,
    is_system_prompt_overwritten: isSystemPromptOverride = false,
    time_factors: timeFactors = null,
    provider = 'openai',
    displayMode = 'price',
    outputMode = 'text',
  } = opts;
  return renderPriceSimpleCore({
    logCurrencyRate: opts.logCurrencyRate,
    modelRatio,
    modelPrice,
    groupRatio,
    user_group_ratio,
    cacheTokens,
    cacheRatio,
    cacheCreationTokens,
    cacheCreationRatio,
    cacheCreationTokens5m,
    cacheCreationRatio5m,
    cacheCreationTokens1h,
    cacheCreationRatio1h,
    image,
    imageRatio,
    isSystemPromptOverride,
    timeFactors,
    displayMode,
    outputMode,
  });
}

export function renderAudioModelPrice(opts) {
  const displayAmount = (amount, digits) =>
    renderDisplayAmountFromCny(amount, opts.logCurrencyRate, digits);
  const {
    prompt_tokens: inputTokens = 0,
    completion_tokens: completionTokens = 0,
    model_ratio: modelRatio = 0,
    model_price: modelPrice = -1,
    completion_ratio: _completionRatio,
    audio_input: audioInputTokens = 0,
    audio_output: audioCompletionTokens = 0,
    audio_ratio: _audioRatio,
    audio_completion_ratio: _audioCompletionRatio,
    group_ratio: _groupRatio,
    user_group_ratio,
    cache_tokens: cacheTokens = 0,
    cache_ratio: cacheRatio = 1.0,
    displayMode = 'price',
    totalRoundDigits = 9,
  } = opts;
  const brv = billingRatioView(
    _groupRatio,
    user_group_ratio,
    opts.time_factors,
  );
  const ratioLabel = brv.ratioType;
  const groupRatio = brv.ratio;
  const completionRatio = _completionRatio ?? 0;
  const audioRatio = parseFloat(_audioRatio ?? 0).toFixed(6);
  const audioCompletionRatio = _audioCompletionRatio ?? 0;

  // 分时价展示归一（与 renderModelPrice 同口径）：分量价乘各自系数，
  // 算式倍率恒用 final/f_in；rel() 是分量相对系数（ScaleComponent 语义）。
  const tfd = brv.tfd;
  const tfs = (c) => (tfd ? tfd.scale(c) : 1);
  const rel = (c) => (tfd ? tfd.scale(c) / tfd.fIn : 1);
  const modelPriceEff =
    modelPrice !== -1 ? modelPrice * tfs('per_call') : modelPrice;

  // 获取货币配置
  const { symbol, ratePerCny } = getDisplayCurrency(opts.logCurrencyRate);

  if (!shouldUseRatioBillingProcess(modelPrice)) {
    if (modelPrice !== -1) {
      return renderBillingArticle([
        buildBillingPriceText('模型价格：{{symbol}}{{price}} / 次', {
          symbol,
          cnyAmount: modelPriceEff,
          ratePerCny,
        }),
        buildBillingPriceText(
          '模型价格 {{symbol}}{{price}} / 次 * {{ratioType}} {{ratio}} = {{symbol}}{{total}}',
          {
            symbol,
            cnyAmount: modelPriceEff,
            ratePerCny,
            ratioType: ratioLabel,
            ratio: groupRatio,
            total: formatBillingDisplayTotal(
              modelPriceEff * groupRatio,
              ratePerCny,
              totalRoundDigits,
            ),
          },
        ),
      ]);
    }

    const inputRatioPrice = modelRatio * tfs('input');
    const completionRatioPrice = modelRatio * completionRatio * tfs('output');
    const cacheHitPrice = modelRatio * cacheRatio * tfs('cache');
    const audioInputPrice = modelRatio * audioRatio * tfs('audio_input');
    const audioOutputPrice =
      modelRatio * audioRatio * audioCompletionRatio * tfs('audio_output');
    const textPrice =
      ((inputTokens - cacheTokens + cacheTokens * cacheRatio * rel('cache')) /
        1000000) *
        inputRatioPrice *
        groupRatio +
      (completionTokens / 1000000) * completionRatioPrice * groupRatio;
    const audioPrice =
      (audioInputTokens / 1000000) * audioInputPrice * groupRatio +
      (audioCompletionTokens / 1000000) * audioOutputPrice * groupRatio;
    const totalPrice = textPrice + audioPrice;

    return renderBillingArticle([
      buildBillingPriceText('输入价格：{{symbol}}{{price}} / 1M tokens', {
        symbol,
        cnyAmount: inputRatioPrice,
        ratePerCny,
      }),
      buildBillingPriceText('输出价格：{{symbol}}{{price}} / 1M tokens', {
        symbol,
        cnyAmount: completionRatioPrice,
        ratePerCny,
      }),
      cacheTokens > 0
        ? buildBillingPriceText(
            '缓存命中价格：{{symbol}}{{price}} / 1M tokens',
            {
              symbol,
              cnyAmount: cacheHitPrice,
              ratePerCny,
            },
          )
        : null,
      buildBillingPriceText('音频输入价格：{{symbol}}{{price}} / 1M tokens', {
        symbol,
        cnyAmount: audioInputPrice,
        ratePerCny,
      }),
      buildBillingPriceText('音频输出价格：{{symbol}}{{price}} / 1M tokens', {
        symbol,
        cnyAmount: audioOutputPrice,
        ratePerCny,
      }),
      buildBillingText(
        '文字输入 {{input}} tokens / 1M tokens * {{symbol}}{{textInputPrice}} + 文字输出 {{completion}} tokens / 1M tokens * {{symbol}}{{textCompPrice}} + 音频输入 {{audioInput}} tokens / 1M tokens * {{symbol}}{{audioInputPrice}} + 音频输出 {{audioCompletion}} tokens / 1M tokens * {{symbol}}{{audioCompPrice}} * {{ratioType}} {{ratio}} = {{symbol}}{{total}}',
        {
          input: inputTokens,
          completion: completionTokens,
          audioInput: audioInputTokens,
          audioCompletion: audioCompletionTokens,
          textInputPrice: formatBillingDisplayPrice(
            inputRatioPrice,
            ratePerCny,
          ),
          textCompPrice: formatBillingDisplayPrice(
            completionRatioPrice,
            ratePerCny,
          ),
          audioInputPrice: formatBillingDisplayPrice(
            audioInputPrice,
            ratePerCny,
          ),
          audioCompPrice: formatBillingDisplayPrice(
            audioOutputPrice,
            ratePerCny,
          ),
          ratioType: ratioLabel,
          ratio: groupRatio,
          symbol,
          total: formatBillingDisplayTotal(
            totalPrice,
            ratePerCny,
            totalRoundDigits,
          ),
        },
      ),
    ]);
  }

  // 1 ratio = ¥2 / 1M tokens
  if (modelPrice !== -1) {
    return i18next.t(
      '模型价格：{{symbol}}{{price}} * {{ratioType}}：{{ratio}} = {{symbol}}{{total}}',
      {
        symbol: symbol,
        price: formatBillingDisplayPrice(modelPriceEff, ratePerCny),
        ratio: groupRatio,
        total: formatBillingDisplayTotal(
          modelPriceEff * groupRatio,
          ratePerCny,
          totalRoundDigits,
        ),
        ratioType: ratioLabel,
      },
    );
  }

  // 音频补全倍率相对「音频输入」而非输入：f_ao/f_ai。
  const relAudioOut = tfd
    ? tfd.scale('audio_output') / tfd.scale('audio_input')
    : 1;
  const modelRatioValue = formatRatioValue(modelRatio * tfs('input'));
  const completionRatioValue = formatRatioValue(
    completionRatio * rel('output'),
  );
  const cacheRatioValue = formatRatioValue(cacheRatio * rel('cache'));
  const audioRatioValue = formatRatioValue(audioRatio * rel('audio_input'));
  const audioCompletionRatioValue = formatRatioValue(
    audioCompletionRatio * relAudioOut,
  );

  const inputRatioPrice = modelRatio * tfs('input');
  const completionRatioPrice =
    modelRatio * formatRatioValue(completionRatio) * tfs('output');

  const effectiveInputTokens =
    inputTokens - cacheTokens + cacheTokens * cacheRatioValue;

  const textPrice =
    (effectiveInputTokens / 1000000) * inputRatioPrice * groupRatio +
    (completionTokens / 1000000) * completionRatioPrice * groupRatio;
  const audioPrice =
    (audioInputTokens / 1000000) *
      inputRatioPrice *
      audioRatioValue *
      groupRatio +
    (audioCompletionTokens / 1000000) *
      inputRatioPrice *
      audioRatioValue *
      audioCompletionRatioValue *
      groupRatio;
  const totalPrice = textPrice + audioPrice;

  return renderBillingArticle([
    buildBillingText(
      '模型倍率 {{modelRatio}}，补全倍率 {{completionRatio}}，音频倍率 {{audioRatio}}，音频补全倍率 {{audioCompletionRatio}}，{{cachePart}}{{ratioType}} {{ratio}}',
      {
        modelRatio: modelRatioValue,
        completionRatio: completionRatioValue,
        audioRatio: audioRatioValue,
        audioCompletionRatio: audioCompletionRatioValue,
        cachePart:
          cacheTokens > 0
            ? `${i18next.t('缓存命中倍率')} ${cacheRatioValue}，`
            : '',
        ratioType: ratioLabel,
        ratio: groupRatio,
      },
    ),
    buildBillingText(
      '普通输入：{{tokens}} / 1M * 模型倍率 {{modelRatio}} * {{ratioType}} {{ratio}} = {{amount}}',
      {
        tokens: Math.max(inputTokens - cacheTokens, 0),
        modelRatio: modelRatioValue,
        ratioType: ratioLabel,
        ratio: groupRatio,
        amount: displayAmount(
          (Math.max(inputTokens - cacheTokens, 0) / 1000000) *
            inputRatioPrice *
            groupRatio,
        ),
      },
    ),
    cacheTokens > 0
      ? buildBillingText(
          '缓存命中：{{tokens}} / 1M * 模型倍率 {{modelRatio}} * 缓存命中倍率 {{cacheRatio}} * {{ratioType}} {{ratio}} = {{amount}}',
          {
            tokens: cacheTokens,
            modelRatio: modelRatioValue,
            cacheRatio: cacheRatioValue,
            ratioType: ratioLabel,
            ratio: groupRatio,
            amount: displayAmount(
              (cacheTokens / 1000000) *
                inputRatioPrice *
                cacheRatioValue *
                groupRatio,
            ),
          },
        )
      : null,
    buildBillingText(
      '文字输出：{{tokens}} / 1M * 模型倍率 {{modelRatio}} * 补全倍率 {{completionRatio}} * {{ratioType}} {{ratio}} = {{amount}}',
      {
        tokens: completionTokens,
        modelRatio: modelRatioValue,
        completionRatio: completionRatioValue,
        ratioType: ratioLabel,
        ratio: groupRatio,
        amount: displayAmount(
          (completionTokens / 1000000) *
            inputRatioPrice *
            completionRatioValue *
            groupRatio,
        ),
      },
    ),
    buildBillingText(
      '音频输入：{{tokens}} / 1M * 模型倍率 {{modelRatio}} * 音频倍率 {{audioRatio}} * {{ratioType}} {{ratio}} = {{amount}}',
      {
        tokens: audioInputTokens,
        modelRatio: modelRatioValue,
        audioRatio: audioRatioValue,
        ratioType: ratioLabel,
        ratio: groupRatio,
        amount: displayAmount(
          (audioInputTokens / 1000000) *
            inputRatioPrice *
            audioRatioValue *
            groupRatio,
        ),
      },
    ),
    buildBillingText(
      '音频输出：{{tokens}} / 1M * 模型倍率 {{modelRatio}} * 音频倍率 {{audioRatio}} * 音频补全倍率 {{audioCompletionRatio}} * {{ratioType}} {{ratio}} = {{amount}}',
      {
        tokens: audioCompletionTokens,
        modelRatio: modelRatioValue,
        audioRatio: audioRatioValue,
        audioCompletionRatio: audioCompletionRatioValue,
        ratioType: ratioLabel,
        ratio: groupRatio,
        amount: displayAmount(
          (audioCompletionTokens / 1000000) *
            inputRatioPrice *
            audioRatioValue *
            audioCompletionRatioValue *
            groupRatio,
        ),
      },
    ),
    buildBillingText(
      '合计：文字部分 {{textTotal}} + 音频部分 {{audioTotal}} = {{total}}',
      {
        textTotal: displayAmount(textPrice),
        audioTotal: displayAmount(audioPrice),
        total: displayAmount(totalPrice, totalRoundDigits),
      },
    ),
  ]);
}

export function renderQuotaWithPrompt(quota, digits) {
  const quotaDisplayType = localStorage.getItem('quota_display_type') || 'USD';
  if (quotaDisplayType !== 'TOKENS') {
    return i18next.t('等价金额：') + renderQuota(quota, digits);
  }
  return '';
}

export function renderClaudeModelPrice(opts) {
  const displayAmount = (amount, digits) =>
    renderDisplayAmountFromCny(amount, opts.logCurrencyRate, digits);
  const {
    prompt_tokens: inputTokens = 0,
    completion_tokens: completionTokens = 0,
    model_ratio: modelRatio = 0,
    model_price: modelPrice = -1,
    completion_ratio: _completionRatio,
    group_ratio: _groupRatio,
    user_group_ratio,
    cache_tokens: cacheTokens = 0,
    cache_ratio: cacheRatio = 1.0,
    cache_creation_tokens: cacheCreationTokens = 0,
    cache_creation_ratio: cacheCreationRatio = 1.0,
    cache_creation_tokens_5m: cacheCreationTokens5m = 0,
    cache_creation_ratio_5m: cacheCreationRatio5m = 1.0,
    cache_creation_tokens_1h: cacheCreationTokens1h = 0,
    cache_creation_ratio_1h: cacheCreationRatio1h = 1.0,
    displayMode = 'price',
    totalRoundDigits = 9,
  } = opts;
  const brv = billingRatioView(
    _groupRatio,
    user_group_ratio,
    opts.time_factors,
  );
  const ratioLabel = brv.ratioType;
  const groupRatio = brv.ratio;
  const completionRatio = _completionRatio ?? 0;

  // 分时价展示归一（与 renderModelPrice 同口径）：分量价乘各自系数，
  // 算式倍率恒用 final/f_in；rel() 是分量相对系数（ScaleComponent 语义），
  // 折进 input 价的 token 折算用它，乘积与后端逐位一致。
  const tfd = brv.tfd;
  const tfs = (c) => (tfd ? tfd.scale(c) : 1);
  const rel = (c) => (tfd ? tfd.scale(c) / tfd.fIn : 1);
  const modelPriceEff =
    modelPrice !== -1 ? modelPrice * tfs('per_call') : modelPrice;

  // 获取货币配置
  const { symbol, ratePerCny } = getDisplayCurrency(opts.logCurrencyRate);

  if (!shouldUseRatioBillingProcess(modelPrice)) {
    if (modelPrice !== -1) {
      return renderBillingArticle([
        buildBillingPriceText('模型价格：{{symbol}}{{price}} / 次', {
          symbol,
          cnyAmount: modelPriceEff,
          ratePerCny,
        }),
        buildBillingPriceText(
          '模型价格 {{symbol}}{{price}} / 次 * {{ratioType}} {{ratio}} = {{symbol}}{{total}}',
          {
            symbol,
            cnyAmount: modelPriceEff,
            ratePerCny,
            ratioType: ratioLabel,
            ratio: groupRatio,
            total: formatBillingDisplayTotal(
              modelPriceEff * groupRatio,
              ratePerCny,
              totalRoundDigits,
            ),
          },
        ),
      ]);
    }

    const inputRatioPrice = modelRatio * tfs('input');
    const completionRatioPrice = modelRatio * completionRatio * tfs('output');
    const cacheRatioPrice = modelRatio * cacheRatio * tfs('cache');
    const cacheCreationRatioPrice =
      modelRatio * cacheCreationRatio * tfs('create_cache');
    const cacheCreationRatioPrice5m =
      modelRatio * cacheCreationRatio5m * tfs('create_cache');
    const cacheCreationRatioPrice1h =
      modelRatio * cacheCreationRatio1h * tfs('create_cache');
    const hasSplitCacheCreation =
      cacheCreationTokens5m > 0 || cacheCreationTokens1h > 0;
    const legacyCacheCreationTokens = hasSplitCacheCreation
      ? 0
      : cacheCreationTokens;
    // token 折算：分量系数互不相同时不能直接折原始倍率——乘 rel() 把
    // 「相对 input 的系数」折进去，乘 inputRatioPrice 后等价于各分量独立计价。
    const effectiveInputTokens =
      inputTokens +
      cacheTokens * cacheRatio * rel('cache') +
      legacyCacheCreationTokens * cacheCreationRatio * rel('create_cache') +
      cacheCreationTokens5m * cacheCreationRatio5m * rel('create_cache') +
      cacheCreationTokens1h * cacheCreationRatio1h * rel('create_cache');
    const price =
      (effectiveInputTokens / 1000000) * inputRatioPrice * groupRatio +
      (completionTokens / 1000000) * completionRatioPrice * groupRatio;
    const unitPrice = (cny) => formatBillingDisplayPrice(cny, ratePerCny);
    const shouldShowCache = cacheTokens > 0;
    const shouldShowLegacyCacheCreation =
      !hasSplitCacheCreation && cacheCreationTokens > 0;
    const shouldShowCacheCreation5m =
      hasSplitCacheCreation && cacheCreationTokens5m > 0;
    const shouldShowCacheCreation1h =
      hasSplitCacheCreation && cacheCreationTokens1h > 0;

    const breakdownSegments = [
      i18next.t('输入 {{input}} tokens / 1M tokens * {{symbol}}{{price}}', {
        input: inputTokens,
        symbol,
        price: unitPrice(inputRatioPrice),
      }),
    ];

    if (shouldShowCache) {
      breakdownSegments.push(
        i18next.t(
          '缓存命中 {{tokens}} tokens / 1M tokens * {{symbol}}{{price}}',
          {
            tokens: cacheTokens,
            symbol,
            price: unitPrice(cacheRatioPrice),
          },
        ),
      );
    }

    if (shouldShowLegacyCacheCreation) {
      breakdownSegments.push(
        i18next.t(
          '缓存创建 {{tokens}} tokens / 1M tokens * {{symbol}}{{price}}',
          {
            tokens: cacheCreationTokens,
            symbol,
            price: unitPrice(cacheCreationRatioPrice),
          },
        ),
      );
    }

    if (shouldShowCacheCreation5m) {
      breakdownSegments.push(
        i18next.t(
          '5m缓存创建 {{tokens}} tokens / 1M tokens * {{symbol}}{{price}}',
          {
            tokens: cacheCreationTokens5m,
            symbol,
            price: unitPrice(cacheCreationRatioPrice5m),
          },
        ),
      );
    }

    if (shouldShowCacheCreation1h) {
      breakdownSegments.push(
        i18next.t(
          '1h缓存创建 {{tokens}} tokens / 1M tokens * {{symbol}}{{price}}',
          {
            tokens: cacheCreationTokens1h,
            symbol,
            price: unitPrice(cacheCreationRatioPrice1h),
          },
        ),
      );
    }

    breakdownSegments.push(
      i18next.t(
        '输出 {{completion}} tokens / 1M tokens * {{symbol}}{{price}}',
        {
          completion: completionTokens,
          symbol,
          price: unitPrice(completionRatioPrice),
        },
      ),
    );

    const breakdownText = breakdownSegments.join(' + ');

    return renderBillingArticle([
      buildBillingPriceText('输入价格：{{symbol}}{{price}} / 1M tokens', {
        symbol,
        cnyAmount: inputRatioPrice,
        ratePerCny,
      }),
      buildBillingPriceText('输出价格：{{symbol}}{{price}} / 1M tokens', {
        symbol,
        cnyAmount: completionRatioPrice,
        ratePerCny,
      }),
      cacheTokens > 0
        ? buildBillingPriceText(
            '缓存命中价格：{{symbol}}{{price}} / 1M tokens',
            {
              symbol,
              cnyAmount: cacheRatioPrice,
              ratePerCny,
            },
          )
        : null,
      !hasSplitCacheCreation && cacheCreationTokens > 0
        ? buildBillingPriceText(
            '缓存创建价格：{{symbol}}{{price}} / 1M tokens',
            {
              symbol,
              cnyAmount: cacheCreationRatioPrice,
              ratePerCny,
            },
          )
        : null,
      hasSplitCacheCreation && cacheCreationTokens5m > 0
        ? buildBillingPriceText(
            '5m缓存创建价格：{{symbol}}{{price}} / 1M tokens',
            {
              symbol,
              cnyAmount: cacheCreationRatioPrice5m,
              ratePerCny,
            },
          )
        : null,
      hasSplitCacheCreation && cacheCreationTokens1h > 0
        ? buildBillingPriceText(
            '1h缓存创建价格：{{symbol}}{{price}} / 1M tokens',
            {
              symbol,
              cnyAmount: cacheCreationRatioPrice1h,
              ratePerCny,
            },
          )
        : null,
      buildBillingText(
        '{{breakdown}} * {{ratioType}} {{ratio}} = {{symbol}}{{total}}',
        {
          breakdown: breakdownText,
          ratioType: ratioLabel,
          ratio: groupRatio,
          symbol,
          total: formatBillingDisplayTotal(price, ratePerCny, totalRoundDigits),
        },
      ),
    ]);
  }

  if (modelPrice !== -1) {
    return i18next.t(
      '模型价格：{{symbol}}{{price}} * {{ratioType}}：{{ratio}} = {{symbol}}{{total}}',
      {
        symbol: symbol,
        price: formatBillingDisplayPrice(modelPriceEff, ratePerCny),
        ratioType: ratioLabel,
        ratio: groupRatio,
        total: formatBillingDisplayTotal(
          modelPriceEff * groupRatio,
          ratePerCny,
          totalRoundDigits,
        ),
      },
    );
  }

  const modelRatioValue = formatRatioValue(modelRatio * tfs('input'));
  const completionRatioValue = formatRatioValue(
    completionRatio * rel('output'),
  );
  const cacheRatioValue = formatRatioValue(cacheRatio * rel('cache'));
  const cacheCreationRatioValue = formatRatioValue(
    cacheCreationRatio * rel('create_cache'),
  );
  const cacheCreationRatio5mValue = formatRatioValue(
    cacheCreationRatio5m * rel('create_cache'),
  );
  const cacheCreationRatio1hValue = formatRatioValue(
    cacheCreationRatio1h * rel('create_cache'),
  );

  const inputRatioPrice = modelRatio * tfs('input');
  const completionRatioPrice =
    modelRatio * formatRatioValue(completionRatio) * tfs('output');

  const hasSplitCacheCreation =
    cacheCreationTokens5m > 0 || cacheCreationTokens1h > 0;
  const shouldShowCache = cacheTokens > 0;
  const shouldShowLegacyCacheCreation =
    !hasSplitCacheCreation && cacheCreationTokens > 0;
  const shouldShowCacheCreation5m =
    hasSplitCacheCreation && cacheCreationTokens5m > 0;
  const shouldShowCacheCreation1h =
    hasSplitCacheCreation && cacheCreationTokens1h > 0;

  const legacyCacheCreationTokens = hasSplitCacheCreation
    ? 0
    : cacheCreationTokens;
  const effectiveInputTokens =
    inputTokens +
    cacheTokens * cacheRatioValue +
    legacyCacheCreationTokens * cacheCreationRatioValue +
    cacheCreationTokens5m * cacheCreationRatio5mValue +
    cacheCreationTokens1h * cacheCreationRatio1hValue;

  const totalAmount =
    (effectiveInputTokens / 1000000) * inputRatioPrice * groupRatio +
    (completionTokens / 1000000) * completionRatioPrice * groupRatio;

  return renderBillingArticle([
    buildBillingText(
      '模型倍率 {{modelRatio}}，输出倍率 {{completionRatio}}，缓存命中倍率 {{cacheRatio}}，{{ratioType}} {{ratio}}',
      {
        modelRatio: modelRatioValue,
        completionRatio: completionRatioValue,
        cacheRatio: cacheRatioValue,
        ratioType: ratioLabel,
        ratio: groupRatio,
      },
    ),
    hasSplitCacheCreation
      ? buildBillingText(
          '缓存创建倍率 5m {{cacheCreationRatio5m}} / 1h {{cacheCreationRatio1h}}',
          {
            cacheCreationRatio5m: cacheCreationRatio5mValue,
            cacheCreationRatio1h: cacheCreationRatio1hValue,
          },
        )
      : buildBillingText('缓存创建倍率 {{cacheCreationRatio}}', {
          cacheCreationRatio: cacheCreationRatioValue,
        }),
    buildBillingText(
      '普通输入：{{tokens}} / 1M * 模型倍率 {{modelRatio}} * {{ratioType}} {{ratio}} = {{amount}}',
      {
        tokens: inputTokens,
        modelRatio: modelRatioValue,
        ratioType: ratioLabel,
        ratio: groupRatio,
        amount: displayAmount(
          (inputTokens / 1000000) * inputRatioPrice * groupRatio,
        ),
      },
    ),
    shouldShowCache
      ? buildBillingText(
          '缓存命中：{{tokens}} / 1M * 模型倍率 {{modelRatio}} * 缓存命中倍率 {{cacheRatio}} * {{ratioType}} {{ratio}} = {{amount}}',
          {
            tokens: cacheTokens,
            modelRatio: modelRatioValue,
            cacheRatio: cacheRatioValue,
            ratioType: ratioLabel,
            ratio: groupRatio,
            amount: displayAmount(
              (cacheTokens / 1000000) *
                inputRatioPrice *
                cacheRatioValue *
                groupRatio,
            ),
          },
        )
      : null,
    shouldShowLegacyCacheCreation
      ? buildBillingText(
          '缓存创建：{{tokens}} / 1M * 模型倍率 {{modelRatio}} * 缓存创建倍率 {{cacheCreationRatio}} * {{ratioType}} {{ratio}} = {{amount}}',
          {
            tokens: cacheCreationTokens,
            modelRatio: modelRatioValue,
            cacheCreationRatio: cacheCreationRatioValue,
            ratioType: ratioLabel,
            ratio: groupRatio,
            amount: displayAmount(
              (cacheCreationTokens / 1000000) *
                inputRatioPrice *
                cacheCreationRatioValue *
                groupRatio,
            ),
          },
        )
      : null,
    shouldShowCacheCreation5m
      ? buildBillingText(
          '5m缓存创建：{{tokens}} / 1M * 模型倍率 {{modelRatio}} * 5m缓存创建倍率 {{cacheCreationRatio5m}} * {{ratioType}} {{ratio}} = {{amount}}',
          {
            tokens: cacheCreationTokens5m,
            modelRatio: modelRatioValue,
            cacheCreationRatio5m: cacheCreationRatio5mValue,
            ratioType: ratioLabel,
            ratio: groupRatio,
            amount: displayAmount(
              (cacheCreationTokens5m / 1000000) *
                inputRatioPrice *
                cacheCreationRatio5mValue *
                groupRatio,
            ),
          },
        )
      : null,
    shouldShowCacheCreation1h
      ? buildBillingText(
          '1h缓存创建：{{tokens}} / 1M * 模型倍率 {{modelRatio}} * 1h缓存创建倍率 {{cacheCreationRatio1h}} * {{ratioType}} {{ratio}} = {{amount}}',
          {
            tokens: cacheCreationTokens1h,
            modelRatio: modelRatioValue,
            cacheCreationRatio1h: cacheCreationRatio1hValue,
            ratioType: ratioLabel,
            ratio: groupRatio,
            amount: displayAmount(
              (cacheCreationTokens1h / 1000000) *
                inputRatioPrice *
                cacheCreationRatio1hValue *
                groupRatio,
            ),
          },
        )
      : null,
    buildBillingText(
      '输出 {{completion}} tokens * 输出倍率 {{completionRatio}}',
      {
        completion: completionTokens,
        completionRatio: completionRatioValue,
      },
    ),
    buildBillingText(
      '输出：{{tokens}} / 1M * 模型倍率 {{modelRatio}} * 输出倍率 {{completionRatio}} * {{ratioType}} {{ratio}} = {{amount}}',
      {
        tokens: completionTokens,
        modelRatio: modelRatioValue,
        completionRatio: completionRatioValue,
        ratioType: ratioLabel,
        ratio: groupRatio,
        amount: displayAmount(
          (completionTokens / 1000000) *
            inputRatioPrice *
            completionRatioValue *
            groupRatio,
        ),
      },
    ),
    buildBillingText('合计：{{total}}', {
      total: displayAmount(totalAmount, totalRoundDigits),
    }),
  ]);
}

export function renderClaudeLogContent(opts) {
  const {
    model_ratio: modelRatio,
    completion_ratio: completionRatio,
    model_price: modelPrice = -1,
    group_ratio: _groupRatio,
    user_group_ratio,
    cache_ratio: cacheRatio = 1.0,
    cache_creation_ratio: cacheCreationRatio = 1.0,
    cache_creation_tokens_5m: cacheCreationTokens5m = 0,
    cache_creation_ratio_5m: cacheCreationRatio5m = 1.0,
    cache_creation_tokens_1h: cacheCreationTokens1h = 0,
    cache_creation_ratio_1h: cacheCreationRatio1h = 1.0,
    displayMode = 'price',
  } = opts;
  const brv = billingRatioView(
    _groupRatio,
    user_group_ratio,
    opts.time_factors,
  );
  const ratioLabel = brv.ratioType;
  const groupRatio = brv.ratio;

  // 分时价展示归一（与 renderModelPrice 同口径）：分量价乘各自系数、
  // 算式倍率恒用 final/f_in（见 billingRatioView）。
  const tfd = brv.tfd;
  const tfs = (c) => (tfd ? tfd.scale(c) : 1);
  const rel = (c) => (tfd ? tfd.scale(c) / tfd.fIn : 1);
  const modelPriceEff =
    modelPrice !== -1 ? modelPrice * tfs('per_call') : modelPrice;

  // 获取货币配置
  const { symbol, ratePerCny } = getDisplayCurrency(opts.logCurrencyRate);

  if (isPriceDisplayMode(displayMode, modelPrice)) {
    if (modelPrice !== -1) {
      return joinBillingSummary([
        i18next.t('模型价格 {{symbol}}{{price}} / 次', {
          symbol,
          price: formatBillingDisplayPrice(modelPriceEff, ratePerCny),
        }),
        getGroupRatioText(groupRatio, brv.userRatio, brv.ratioType),
      ]);
    }

    const parts = [
      i18next.t('输入价格 {{symbol}}{{price}} / 1M tokens', {
        symbol,
        price: formatBillingDisplayPrice(modelRatio * tfs('input'), ratePerCny),
      }),
      i18next.t('输出价格 {{symbol}}{{price}} / 1M tokens', {
        symbol,
        price: formatBillingDisplayPrice(
          modelRatio * completionRatio * tfs('output'),
          ratePerCny,
        ),
      }),
      i18next.t('缓存命中价格 {{symbol}}{{price}} / 1M tokens', {
        symbol,
        price: formatBillingDisplayPrice(
          modelRatio * cacheRatio * tfs('cache'),
          ratePerCny,
        ),
      }),
    ];
    const hasSplitCacheCreation =
      cacheCreationTokens5m > 0 || cacheCreationTokens1h > 0;
    appendPricePart(
      parts,
      hasSplitCacheCreation && cacheCreationTokens5m > 0,
      '5m缓存创建价格 {{symbol}}{{price}} / 1M tokens',
      {
        symbol,
        price: formatBillingDisplayPrice(
          modelRatio * cacheCreationRatio5m * tfs('create_cache'),
          ratePerCny,
        ),
      },
    );
    appendPricePart(
      parts,
      hasSplitCacheCreation && cacheCreationTokens1h > 0,
      '1h缓存创建价格 {{symbol}}{{price}} / 1M tokens',
      {
        symbol,
        price: formatBillingDisplayPrice(
          modelRatio * cacheCreationRatio1h * tfs('create_cache'),
          ratePerCny,
        ),
      },
    );
    appendPricePart(
      parts,
      !hasSplitCacheCreation,
      '缓存创建价格 {{symbol}}{{price}} / 1M tokens',
      {
        symbol,
        price: formatBillingDisplayPrice(
          modelRatio * cacheCreationRatio * tfs('create_cache'),
          ratePerCny,
        ),
      },
    );
    parts.push(getGroupRatioText(groupRatio, brv.userRatio, brv.ratioType));
    return joinBillingSummary(parts);
  }

  if (modelPrice !== -1) {
    return i18next.t('模型价格 {{symbol}}{{price}}，{{ratioType}} {{ratio}}', {
      symbol: symbol,
      price: formatBillingDisplayPrice(modelPriceEff, ratePerCny),
      ratioType: ratioLabel,
      ratio: groupRatio,
    });
  } else {
    const hasSplitCacheCreation =
      cacheCreationTokens5m > 0 || cacheCreationTokens1h > 0;
    const shouldShowCacheCreation5m =
      hasSplitCacheCreation && cacheCreationTokens5m > 0;
    const shouldShowCacheCreation1h =
      hasSplitCacheCreation && cacheCreationTokens1h > 0;

    let cacheCreationPart = null;
    if (hasSplitCacheCreation) {
      if (shouldShowCacheCreation5m && shouldShowCacheCreation1h) {
        cacheCreationPart = i18next.t(
          '缓存创建倍率 5m {{cacheCreationRatio5m}} / 1h {{cacheCreationRatio1h}}',
          {
            cacheCreationRatio5m: cacheCreationRatio5m * rel('create_cache'),
            cacheCreationRatio1h: cacheCreationRatio1h * rel('create_cache'),
          },
        );
      } else if (shouldShowCacheCreation5m) {
        cacheCreationPart = i18next.t(
          '缓存创建倍率 5m {{cacheCreationRatio5m}}',
          {
            cacheCreationRatio5m: cacheCreationRatio5m * rel('create_cache'),
          },
        );
      } else if (shouldShowCacheCreation1h) {
        cacheCreationPart = i18next.t(
          '缓存创建倍率 1h {{cacheCreationRatio1h}}',
          {
            cacheCreationRatio1h: cacheCreationRatio1h * rel('create_cache'),
          },
        );
      }
    }

    if (!cacheCreationPart) {
      cacheCreationPart = i18next.t('缓存创建倍率 {{cacheCreationRatio}}', {
        cacheCreationRatio: cacheCreationRatio * rel('create_cache'),
      });
    }

    const parts = [
      i18next.t('模型倍率 {{modelRatio}}', {
        modelRatio: modelRatio * tfs('input'),
      }),
      i18next.t('输出倍率 {{completionRatio}}', {
        completionRatio: completionRatio * rel('output'),
      }),
      i18next.t('缓存命中倍率 {{cacheRatio}}', {
        cacheRatio: cacheRatio * rel('cache'),
      }),
      cacheCreationPart,
      i18next.t('{{ratioType}} {{ratio}}', {
        ratioType: ratioLabel,
        ratio: groupRatio,
      }),
    ];

    return parts.join('，');
  }
}

// 已统一至 renderModelPriceSimple，若仍有遗留引用，请改为传入 provider='claude'

/**
 * rehype 插件：将段落等文本节点拆分为逐词 <span>，并添加淡入动画 class。
 * 仅在流式渲染阶段使用，避免已渲染文字重复动画。
 */
export function rehypeSplitWordsIntoSpans(options = {}) {
  const { previousContentLength = 0 } = options;

  return (tree) => {
    let currentCharCount = 0; // 当前已处理的字符数

    visit(tree, 'element', (node) => {
      if (
        ['p', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'li', 'strong'].includes(
          node.tagName,
        ) &&
        node.children
      ) {
        const newChildren = [];
        node.children.forEach((child) => {
          if (child.type === 'text') {
            try {
              // 使用 Intl.Segmenter 精准拆分中英文及标点
              const segmenter = new Intl.Segmenter('zh', {
                granularity: 'word',
              });
              const segments = segmenter.segment(child.value);

              Array.from(segments)
                .map((seg) => seg.segment)
                .filter(Boolean)
                .forEach((word) => {
                  const wordStartPos = currentCharCount;
                  const wordEndPos = currentCharCount + word.length;

                  // 判断这个词是否是新增的（在 previousContentLength 之后）
                  const isNewContent = wordStartPos >= previousContentLength;

                  newChildren.push({
                    type: 'element',
                    tagName: 'span',
                    properties: {
                      className: isNewContent ? ['animate-fade-in'] : [],
                    },
                    children: [{ type: 'text', value: word }],
                  });

                  currentCharCount = wordEndPos;
                });
            } catch (_) {
              // Fallback：如果浏览器不支持 Segmenter
              const textStartPos = currentCharCount;
              const isNewContent = textStartPos >= previousContentLength;

              if (isNewContent) {
                // 新内容，添加动画
                newChildren.push({
                  type: 'element',
                  tagName: 'span',
                  properties: {
                    className: ['animate-fade-in'],
                  },
                  children: [{ type: 'text', value: child.value }],
                });
              } else {
                // 旧内容，不添加动画
                newChildren.push(child);
              }

              currentCharCount += child.value.length;
            }
          } else {
            newChildren.push(child);
          }
        });
        node.children = newChildren;
      }
    });
  };
}
