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

import { Toast, Pagination } from '@douyinfe/semi-ui';
import { toastConstants, BILLING_PRICING_VARS } from '../constants';
import { getQuotaPerYuan } from './quota';
import { getModelPricingCurrencyConfig } from './modelPriceCurrency';
import { getExprPriceScale } from './exprPrice';
import {
  parseTiersFromExpr,
  selectHeadlineTier,
  stripStringLiterals,
} from './billingExprTerms';
import React from 'react';
import { toast } from 'react-toastify';
import {
  THINK_TAG_REGEX,
  MESSAGE_ROLES,
} from '../constants/playground.constants';
import { TABLE_COMPACT_MODES_KEY } from '../constants';
import { MOBILE_BREAKPOINT } from '../hooks/common/useIsMobile';
// 纯计算部分拆出去的两个模块（不引 UI 依赖，手机端可直接 import，不必手抄）。
// 必须 import 进来而不是 `export ... from`：本文件内部要调用它们，
// 纯重导出不会在模块作用域建立绑定，运行时抛 ReferenceError 且构建期不报错。
import { buildLoginUrl } from './authRedirect';
import { formatPriceWithCeiling } from './priceFormat';
import {
  videoResolutionRank,
  videoSecondsRank,
  flattenVideoMatrix,
  flattenPerImagePricing,
  perImagePriceRange,
  perImagePixelRangeLabel,
  VIDEO_PER_SECOND_COLUMN,
} from './videoMatrix';
import {
  entitlementPointsForCny,
  formatVideoEntitlementPoints,
} from './entitlementPricing';
// 折扣展示口径同样是纯计算，拆出去给手机端共用（helpers/utils.jsx 被 mobile 的
// vite 配置整模块 shim 掉，放这里手机端拿不到）
import {
  getGroupDiscountInfo,
  getNormalRatio,
  clampTimeLabel,
  getTimeRatioView,
  getTimePriceDelta,
  formatWindowDays,
  formatWindowRange,
  buildTimeWindowRows,
  formatTimePrices,
} from './discount';

export {
  getGroupDiscountInfo,
  getNormalRatio,
  clampTimeLabel,
  getTimeRatioView,
  getTimePriceDelta,
  formatWindowDays,
  formatWindowRange,
  buildTimeWindowRows,
  formatTimePrices,
};

const HTMLToastContent = ({ htmlContent }) => {
  return <div dangerouslySetInnerHTML={{ __html: htmlContent }} />;
};
export default HTMLToastContent;
export function isAdmin() {
  let user = localStorage.getItem('user');
  if (!user) return false;
  user = JSON.parse(user);
  return user.role >= 10;
}

export function isRoot() {
  let user = localStorage.getItem('user');
  if (!user) return false;
  user = JSON.parse(user);
  return user.role >= 100;
}

export function getSystemName() {
  let system_name = localStorage.getItem('system_name');
  if (!system_name) return 'New API';
  return system_name;
}

export function getLogo() {
  let logo = localStorage.getItem('logo');
  if (!logo) return '/logo.png';
  return logo;
}

export function getUserIdFromLocalStorage() {
  let user = localStorage.getItem('user');
  if (!user) return -1;
  user = JSON.parse(user);
  return user.id;
}

// 是否包含中日韩(CJK)字符。用于判定提示词是否需要中译英。
// 覆盖基本汉字(一-鿿)与扩展 A(㐀-䶿);日文假名不在音效场景内,按需扩展。
export function containsCJK(str) {
  return /[一-鿿㐀-䶿]/.test(str || '');
}

export function getFooterHTML() {
  return localStorage.getItem('footer_html');
}

export async function copy(text) {
  let okay = true;
  try {
    await navigator.clipboard.writeText(text);
  } catch (e) {
    try {
      // 构建 textarea 执行复制命令，保留多行文本格式
      const textarea = window.document.createElement('textarea');
      textarea.value = text;
      textarea.setAttribute('readonly', '');
      textarea.style.position = 'fixed';
      textarea.style.left = '-9999px';
      textarea.style.top = '-9999px';
      window.document.body.appendChild(textarea);
      textarea.select();
      window.document.execCommand('copy');
      window.document.body.removeChild(textarea);
    } catch (e) {
      okay = false;
      console.error(e);
    }
  }
  return okay;
}

// isMobile 函数已移除，请改用 useIsMobile Hook

let showErrorOptions = { autoClose: toastConstants.ERROR_TIMEOUT };
let showWarningOptions = { autoClose: toastConstants.WARNING_TIMEOUT };
let showSuccessOptions = { autoClose: toastConstants.SUCCESS_TIMEOUT };
let showInfoOptions = { autoClose: toastConstants.INFO_TIMEOUT };
let showNoticeOptions = { autoClose: false };

const isMobileScreen = window.matchMedia(
  `(max-width: ${MOBILE_BREAKPOINT - 1}px)`,
).matches;
if (isMobileScreen) {
  showErrorOptions.position = 'top-center';
  // showErrorOptions.transition = 'flip';

  showSuccessOptions.position = 'top-center';
  // showSuccessOptions.transition = 'flip';

  showInfoOptions.position = 'top-center';
  // showInfoOptions.transition = 'flip';

  showNoticeOptions.position = 'top-center';
  // showNoticeOptions.transition = 'flip';
}

// 登录已过期(会话 cookie 到期)时统一收口：清本地登录态并跳登录页。
//
// 前端的登录态是 localStorage['user']，而会话 cookie 是 HttpOnly——JS 感知不到它没了，
// 于是页面看着还登着，一操作才冒一句「无权进行此操作，未登录且未提供 access token」
// (i18n auth.not_logged_in，后端 401)。这句话对用户毫无信息量，直接送去重新登录才对。
//
// 抽成函数是因为有两个入口：axios 拦截器(所有请求，含 skipErrorHandler 的)与 showError
// (少数直接拿着 AxiosError 调用的地方)。两处必须同一套行为，否则又会分叉。
let redirectingToLogin = false;

export function handleUnauthorized() {
  // 本地登录态先清掉：即使下面因为已在登录页而不跳转，也不该留着一个假的已登录状态。
  localStorage.removeItem('user');
  // 登录/注册/找回/OAuth 回调页上的 401 是正常的(比如登录前探测身份)，再跳一次就成环了。
  if (
    /(^|\/)(login|register|reset|oauth)(\/|$)/.test(window.location.pathname)
  ) {
    return;
  }
  // 一个页面常常并发好几个请求，过期时会同时 401；只跳第一次。
  if (redirectingToLogin) return;
  redirectingToLogin = true;
  // 手机端(basename /m)不用单独处理：/login 命中 mobile-router 的 UA 跳转规则，
  // 会被送到 /m/login，query 也一并保留（mobile-router.go 的 :99-101）。
  // ?expired=true 由登录页读出来提示「登录已过期」，?redirect= 用来登录后回到原页。
  window.location.href = buildLoginUrl('/login');
}

export function showError(error) {
  console.error(error);
  if (error.message) {
    if (error.name === 'AxiosError') {
      // 网络错误(超时/断网)时没有 response，直接读 .status 会抛 TypeError，
      // 把原本要展示的错误变成一个控制台异常。
      switch (error.response?.status) {
        case 401:
          handleUnauthorized();
          break;
        case 429:
          Toast.error('错误：请求次数过多，请稍后再试！');
          break;
        case 500:
          Toast.error('错误：服务器内部错误，请联系管理员！');
          break;
        case 405:
          Toast.info('本站仅作演示之用，无服务端！');
          break;
        default:
          Toast.error('错误：' + error.message);
      }
      return;
    }
    Toast.error('错误：' + error.message);
  } else {
    Toast.error('错误：' + error);
  }
}

export function showWarning(message) {
  Toast.warning(message);
}

export function showSuccess(message) {
  Toast.success(message);
}

export function showInfo(message) {
  Toast.info(message);
}

export function showNotice(message, isHTML = false) {
  if (isHTML) {
    toast(<HTMLToastContent htmlContent={message} />, showNoticeOptions);
  } else {
    Toast.info(message);
  }
}

export function openPage(url) {
  window.open(url);
}

export function removeTrailingSlash(url) {
  if (!url) return '';
  if (url.endsWith('/')) {
    return url.slice(0, -1);
  } else {
    return url;
  }
}

export function getTodayStartTimestamp() {
  var now = new Date();
  now.setHours(0, 0, 0, 0);
  return Math.floor(now.getTime() / 1000);
}

export function timestamp2string(timestamp) {
  let date = new Date(timestamp * 1000);
  let year = date.getFullYear().toString();
  let month = (date.getMonth() + 1).toString();
  let day = date.getDate().toString();
  let hour = date.getHours().toString();
  let minute = date.getMinutes().toString();
  let second = date.getSeconds().toString();
  if (month.length === 1) {
    month = '0' + month;
  }
  if (day.length === 1) {
    day = '0' + day;
  }
  if (hour.length === 1) {
    hour = '0' + hour;
  }
  if (minute.length === 1) {
    minute = '0' + minute;
  }
  if (second.length === 1) {
    second = '0' + second;
  }
  return (
    year + '-' + month + '-' + day + ' ' + hour + ':' + minute + ':' + second
  );
}

export function timestamp2string1(
  timestamp,
  dataExportDefaultTime = 'hour',
  showYear = false,
) {
  let date = new Date(timestamp * 1000);
  let year = date.getFullYear();
  let month = (date.getMonth() + 1).toString();
  let day = date.getDate().toString();
  let hour = date.getHours().toString();
  if (month.length === 1) {
    month = '0' + month;
  }
  if (day.length === 1) {
    day = '0' + day;
  }
  if (hour.length === 1) {
    hour = '0' + hour;
  }
  // 仅在跨年时显示年份
  let str = showYear ? year + '-' + month + '-' + day : month + '-' + day;
  if (dataExportDefaultTime === 'hour') {
    str += ' ' + hour + ':00';
  } else if (dataExportDefaultTime === 'week') {
    let nextWeek = new Date(timestamp * 1000 + 6 * 24 * 60 * 60 * 1000);
    let nextWeekYear = nextWeek.getFullYear();
    let nextMonth = (nextWeek.getMonth() + 1).toString();
    let nextDay = nextWeek.getDate().toString();
    if (nextMonth.length === 1) {
      nextMonth = '0' + nextMonth;
    }
    if (nextDay.length === 1) {
      nextDay = '0' + nextDay;
    }
    // 周视图结束日期也仅在跨年时显示年份
    let nextStr = showYear
      ? nextWeekYear + '-' + nextMonth + '-' + nextDay
      : nextMonth + '-' + nextDay;
    str += ' - ' + nextStr;
  }
  return str;
}

// 检查时间戳数组是否跨年
export function isDataCrossYear(timestamps) {
  if (!timestamps || timestamps.length === 0) return false;
  const years = new Set(
    timestamps.map((ts) => new Date(ts * 1000).getFullYear()),
  );
  return years.size > 1;
}

export function downloadTextAsFile(text, filename) {
  let blob = new Blob([text], { type: 'text/plain;charset=utf-8' });
  let url = URL.createObjectURL(blob);
  let a = document.createElement('a');
  a.href = url;
  a.download = filename;
  a.click();
}

export const verifyJSON = (str) => {
  try {
    JSON.parse(str);
  } catch (e) {
    return false;
  }
  return true;
};

export function verifyJSONPromise(value) {
  try {
    JSON.parse(value);
    return Promise.resolve();
  } catch (e) {
    return Promise.reject('不是合法的 JSON 字符串');
  }
}

export function shouldShowPrompt(id) {
  let prompt = localStorage.getItem(`prompt-${id}`);
  return !prompt;
}

export function setPromptShown(id) {
  localStorage.setItem(`prompt-${id}`, 'true');
}

/**
 * 比较两个对象的属性，找出有变化的属性，并返回包含变化属性信息的数组
 * @param {Object} oldObject - 旧对象
 * @param {Object} newObject - 新对象
 * @return {Array} 包含变化属性信息的数组，每个元素是一个对象，包含 key, oldValue 和 newValue
 */
export function compareObjects(oldObject, newObject) {
  const changedProperties = [];

  // 比较两个对象的属性
  for (const key in oldObject) {
    if (oldObject.hasOwnProperty(key) && newObject.hasOwnProperty(key)) {
      if (oldObject[key] !== newObject[key]) {
        changedProperties.push({
          key: key,
          oldValue: oldObject[key],
          newValue: newObject[key],
        });
      }
    }
  }

  return changedProperties;
}

// playground message

// 生成唯一ID
let messageId = 4;
export const generateMessageId = () => `${messageId++}`;

// 提取消息中的文本内容
export const getTextContent = (message) => {
  if (!message || !message.content) return '';

  if (Array.isArray(message.content)) {
    const textContent = message.content.find((item) => item.type === 'text');
    return textContent?.text || '';
  }
  return typeof message.content === 'string' ? message.content : '';
};

// 处理 think 标签
export const processThinkTags = (content, reasoningContent = '') => {
  if (!content || !content.includes('<think>')) {
    return { content, reasoningContent };
  }

  const thoughts = [];
  const replyParts = [];
  let lastIndex = 0;
  let match;

  THINK_TAG_REGEX.lastIndex = 0;
  while ((match = THINK_TAG_REGEX.exec(content)) !== null) {
    replyParts.push(content.substring(lastIndex, match.index));
    thoughts.push(match[1]);
    lastIndex = match.index + match[0].length;
  }
  replyParts.push(content.substring(lastIndex));

  const processedContent = replyParts
    .join('')
    .replace(/<\/?think>/g, '')
    .trim();
  const thoughtsStr = thoughts.join('\n\n---\n\n');
  const processedReasoningContent =
    reasoningContent && thoughtsStr
      ? `${reasoningContent}\n\n---\n\n${thoughtsStr}`
      : reasoningContent || thoughtsStr;

  return {
    content: processedContent,
    reasoningContent: processedReasoningContent,
  };
};

// 处理未完成的 think 标签
export const processIncompleteThinkTags = (content, reasoningContent = '') => {
  if (!content) return { content: '', reasoningContent };

  const lastOpenThinkIndex = content.lastIndexOf('<think>');
  if (lastOpenThinkIndex === -1) {
    return processThinkTags(content, reasoningContent);
  }

  const fragmentAfterLastOpen = content.substring(lastOpenThinkIndex);
  if (!fragmentAfterLastOpen.includes('</think>')) {
    const unclosedThought = fragmentAfterLastOpen
      .substring('<think>'.length)
      .trim();
    const cleanContent = content.substring(0, lastOpenThinkIndex);
    const processedReasoningContent = unclosedThought
      ? reasoningContent
        ? `${reasoningContent}\n\n---\n\n${unclosedThought}`
        : unclosedThought
      : reasoningContent;

    return processThinkTags(cleanContent, processedReasoningContent);
  }

  return processThinkTags(content, reasoningContent);
};

// 构建消息内容（包含图片）
export const buildMessageContent = (
  textContent,
  imageUrls = [],
  imageEnabled = false,
) => {
  if (!textContent && (!imageUrls || imageUrls.length === 0)) {
    return '';
  }

  const validImageUrls = imageUrls.filter((url) => url && url.trim() !== '');

  if (imageEnabled && validImageUrls.length > 0) {
    return [
      { type: 'text', text: textContent || '' },
      ...validImageUrls.map((url) => ({
        type: 'image_url',
        image_url: { url: url.trim() },
      })),
    ];
  }

  return textContent || '';
};

// 创建新消息
export const createMessage = (role, content, options = {}) => ({
  role,
  content,
  createAt: Date.now(),
  id: generateMessageId(),
  ...options,
});

// 创建加载中的助手消息
export const createLoadingAssistantMessage = () =>
  createMessage(MESSAGE_ROLES.ASSISTANT, '', {
    reasoningContent: '',
    isReasoningExpanded: true,
    isThinkingComplete: false,
    hasAutoCollapsed: false,
    status: 'loading',
  });

// 检查消息是否包含图片
export const hasImageContent = (message) => {
  return (
    message &&
    Array.isArray(message.content) &&
    message.content.some((item) => item.type === 'image_url')
  );
};

// 从出站正文里剔除 <think> 段。content 可能是字符串,也可能是多模态数组(见
// buildMessageContent),后者只处理 text 项,图片原样带走。
const stripThinkForAPI = (content) => {
  if (typeof content === 'string') {
    return processIncompleteThinkTags(content, '').content;
  }
  if (Array.isArray(content)) {
    return content.map((item) =>
      item?.type === 'text'
        ? {
            ...item,
            text: processIncompleteThinkTags(item.text || '', '').content,
          }
        : item,
    );
  }
  return content;
};

// 格式化消息用于API请求
// 助手的思考不回传:同一段信息,上游用 reasoning_content 字段送来时本函数天然丢掉
// (只取 role/content),用正文内联 <think> 送来时却原样带回去——同样的东西因传输形式
// 不同而区别对待,说不通。多数推理模型也明确要求别把思考塞回上下文,且它会逐轮累积、
// 重复计费。只处理 assistant:用户自己在提问里打的 <think> 是正经内容,不能动。
export const formatMessageForAPI = (message) => {
  if (!message) return null;

  return {
    role: message.role,
    content:
      message.role === MESSAGE_ROLES.ASSISTANT
        ? stripThinkForAPI(message.content)
        : message.content,
  };
};

// 验证消息是否有效
export const isValidMessage = (message) => {
  return message && message.role && (message.content || message.content === '');
};

// 获取最后一条用户消息
export const getLastUserMessage = (messages) => {
  if (!Array.isArray(messages)) return null;

  for (let i = messages.length - 1; i >= 0; i--) {
    if (messages[i].role === MESSAGE_ROLES.USER) {
      return messages[i];
    }
  }
  return null;
};

// 获取最后一条助手消息
export const getLastAssistantMessage = (messages) => {
  if (!Array.isArray(messages)) return null;

  for (let i = messages.length - 1; i >= 0; i--) {
    if (messages[i].role === MESSAGE_ROLES.ASSISTANT) {
      return messages[i];
    }
  }
  return null;
};

// 计算相对时间（几天前、几小时前等）
export const getRelativeTime = (publishDate) => {
  if (!publishDate) return '';

  const now = new Date();
  const pubDate = new Date(publishDate);

  // 如果日期无效，返回原始字符串
  if (isNaN(pubDate.getTime())) return publishDate;

  const diffMs = now.getTime() - pubDate.getTime();
  const diffSeconds = Math.floor(diffMs / 1000);
  const diffMinutes = Math.floor(diffSeconds / 60);
  const diffHours = Math.floor(diffMinutes / 60);
  const diffDays = Math.floor(diffHours / 24);
  const diffWeeks = Math.floor(diffDays / 7);
  const diffMonths = Math.floor(diffDays / 30);
  const diffYears = Math.floor(diffDays / 365);

  // 如果是未来时间，显示具体日期
  if (diffMs < 0) {
    return formatDateString(pubDate);
  }

  // 根据时间差返回相应的描述
  if (diffSeconds < 60) {
    return '刚刚';
  } else if (diffMinutes < 60) {
    return `${diffMinutes} 分钟前`;
  } else if (diffHours < 24) {
    return `${diffHours} 小时前`;
  } else if (diffDays < 7) {
    return `${diffDays} 天前`;
  } else if (diffWeeks < 4) {
    return `${diffWeeks} 周前`;
  } else if (diffMonths < 12) {
    return `${diffMonths} 个月前`;
  } else if (diffYears < 2) {
    return '1 年前';
  } else {
    // 超过2年显示具体日期
    return formatDateString(pubDate);
  }
};

// 格式化日期字符串
export const formatDateString = (date) => {
  const year = date.getFullYear();
  const month = String(date.getMonth() + 1).padStart(2, '0');
  const day = String(date.getDate()).padStart(2, '0');
  return `${year}-${month}-${day}`;
};

// 格式化日期时间字符串（包含时间）
export const formatDateTimeString = (date) => {
  const year = date.getFullYear();
  const month = String(date.getMonth() + 1).padStart(2, '0');
  const day = String(date.getDate()).padStart(2, '0');
  const hours = String(date.getHours()).padStart(2, '0');
  const minutes = String(date.getMinutes()).padStart(2, '0');
  return `${year}-${month}-${day} ${hours}:${minutes}`;
};

function readTableCompactModes() {
  try {
    const json = localStorage.getItem(TABLE_COMPACT_MODES_KEY);
    return json ? JSON.parse(json) : {};
  } catch {
    return {};
  }
}

function writeTableCompactModes(modes) {
  try {
    localStorage.setItem(TABLE_COMPACT_MODES_KEY, JSON.stringify(modes));
  } catch {
    // ignore
  }
}

export function getTableCompactMode(tableKey = 'global') {
  const modes = readTableCompactModes();
  return !!modes[tableKey];
}

export function setTableCompactMode(compact, tableKey = 'global') {
  const modes = readTableCompactModes();
  modes[tableKey] = compact;
  writeTableCompactModes(modes);
}

// -------------------------------
// Select 组件统一过滤逻辑
// 使用方式： <Select filter={selectFilter} ... />
// 统一的 Select 搜索过滤逻辑 -- 支持同时匹配 option.value 与 option.label
export const selectFilter = (input, option) => {
  if (!input) return true;

  const keyword = input.trim().toLowerCase();
  const valueText = (option?.value ?? '').toString().toLowerCase();
  const labelText = (option?.label ?? '').toString().toLowerCase();

  return valueText.includes(keyword) || labelText.includes(keyword);
};

// -------------------------------
// 模型定价计算工具函数
// 实现挪到 ./priceFormat，好让手机端直接复用而不是抄一份
// （utils.jsx 会传染桌面依赖、在 mobile 侧被整模块 shim 掉）。
//
// 见文件头 import：必须 import 再 export，`export { X } from './x'` 是纯重导出、
// 不建立本地绑定，而本文件内部还要调用它（下面三处）。
export { formatPriceWithCeiling };

/**
 * 取某个分组下某个模型的**实际**倍率。
 *
 * 分组倍率不再是整组一个数：管理员可以给分组内单个模型配折扣（分组管理 → 模型折扣）。
 * 后端在 /api/pricing 的 group_model_ratio 里下发**已展开通配、已算完三层**的终值，
 * 前端只做这一步查表——通配匹配放在前端就要在 classic / default / mobile 各写一遍，
 * 那是三份可能算错的价。
 *
 * @param {Record<string, number>} groupRatio 分组基础倍率
 * @param {Record<string, Record<string, number>>} groupModelRatio 分组 → 模型 → 终值倍率
 */
export const getEffectiveGroupRatio = (
  groupRatio,
  groupModelRatio,
  group,
  modelName,
) => {
  const perModel = groupModelRatio?.[group]?.[modelName];
  return perModel !== undefined ? perModel : groupRatio?.[group];
};

// 某个模型在某个分组下能不能用积分抵扣。
//
// **与下面 calculateModelPrice 里算积分价那段是同一套规则**（全局开关 + 单位积分额度
// > 0 + 模型在渠道白名单里 + 该模型用的分组在积分分组里）。抽成导出的纯函数，是为了让
// 模型广场的「仅看可积分抵扣」筛选与积分价展示读同一份判据 —— 各写一份的话，迟早出现
// 「筛出来的模型点进去却没有积分价」，而且不报错。
//
// selectedGroup 传具体分组时，那个分组必须**同时**在模型可用分组与积分分组里；传
// 'all'/空则只要有一个可用分组命中即可。白名单为 null = 后端没启用渠道白名单那一层，
// 退回只看分组的旧口径。
export const isPointsEligible = (
  model,
  { pointsConfig, selectedGroup } = {},
) => {
  if (!pointsConfig?.enabled || !(pointsConfig?.quotaPerPoint > 0))
    return false;
  const whitelist = pointsConfig.enabledModels;
  if (Array.isArray(whitelist) && !whitelist.includes(model?.model_name)) {
    return false;
  }
  const groups = Array.isArray(model?.enable_groups) ? model.enable_groups : [];
  const pointGroups = pointsConfig.enabledGroups || [];
  if (selectedGroup && selectedGroup !== 'all') {
    return (
      pointGroups.includes(selectedGroup) && groups.includes(selectedGroup)
    );
  }
  return groups.some((g) => pointGroups.includes(g));
};

export const calculateModelPrice = ({
  record,
  selectedGroup,
  groupRatio,
  groupModelRatio,
  displayPrice: formatDisplayPrice,
  quotaDisplayType = 'CNY',
  precision = 2,
  pointsEnabled = false,
  quotaPerPoint = 0,
  pointsEnabledGroups = [],
  // 允许积分抵扣的模型名单。null = 后端未启用渠道白名单，只按分组判（旧口径）。
  // 分组合并之后单看分组会把外采模型也标成「可用积分」，实际扣的是余额。
  pointsEnabledModels = null,
  // 套餐权益：该模型的覆盖情况（null = 未登录 / 无套餐 / 未被覆盖）与算力点换算率。
  // 与积分同构地追加一行「套餐内」价，不改变原价的主次地位——算力点烧完就按原价扣，
  // 把原价弱化恰恰是在用户最需要知道「超了要花多少」的时候把它藏起来。
  entitlementCoverage = null,
  quotaPerComputePoint = 0,
  // 逐分量折算系数映射 group_model_component_scale[分组][模型][分量]（后端按时段算好）。
  // 时段价可以只改某一个分量（只改缓存、只改输出…），每个价格行都要按自己的系数折算。
  // 不传 = 全部按 1，行为与改造前逐位一致。
  componentScaleMap = null,
}) => {
  const displayCurrency = getModelPricingCurrencyConfig(record);
  if (!displayCurrency) {
    return { priceUnavailable: true };
  }
  const displayPrice =
    formatDisplayPrice ??
    ((cny, digits) =>
      `${displayCurrency.symbol}${(cny * displayCurrency.ratePerCny).toFixed(digits)}`);
  // 1. 选择实际使用的分组
  let usedGroup = selectedGroup;
  let usedGroupRatio = getEffectiveGroupRatio(
    groupRatio,
    groupModelRatio,
    selectedGroup,
    record.model_name,
  );

  if (selectedGroup === 'all' || usedGroupRatio === undefined) {
    // 在模型可用分组中选择倍率最小的分组，若无则使用 1
    //
    // 比的必须是**该模型在各分组下的实际倍率**而不是分组基础倍率：配了模型折扣后
    // 两者会分叉，拿基础倍率挑出来的「最优分组」可能根本不是最便宜的那个。
    let minRatio = Number.POSITIVE_INFINITY;
    if (
      Array.isArray(record.enable_groups) &&
      record.enable_groups.length > 0
    ) {
      record.enable_groups.forEach((g) => {
        const r = getEffectiveGroupRatio(
          groupRatio,
          groupModelRatio,
          g,
          record.model_name,
        );
        if (r !== undefined && r < minRatio) {
          minRatio = r;
          usedGroup = g;
          usedGroupRatio = r;
        }
      });
    }

    // 如果找不到合适分组倍率，回退为 1
    if (usedGroupRatio === undefined) {
      usedGroupRatio = 1;
    }
  }

  // 有效补全倍率：有时段覆盖就用后端的此刻值，否则用基础值。
  // componentScale(comp) = 该分量的时段折算系数（未配置 = 1）
  const componentScale = (comp) => {
    const v = Number(
      componentScaleMap?.[usedGroup]?.[record.model_name]?.[comp],
    );
    return v > 0 ? v : 1;
  };
  const effectiveCompletionRatio =
    Number(record.completion_ratio) * componentScale('output');
  const effectiveCacheRatio =
    Number(record.cache_ratio) * componentScale('cache');
  const effectiveCreateCacheRatio =
    Number(record.create_cache_ratio) * componentScale('create_cache');
  const effectiveImageRatio =
    Number(record.image_ratio) * componentScale('image');
  const effectiveAudioRatio =
    Number(record.audio_ratio) * componentScale('audio_input');
  const effectiveAudioCompletionRatio =
    Number(record.audio_completion_ratio) *
    (componentScale('audio_output') / componentScale('audio_input'));

  // 2. 动态计费（tiered_expr）
  if (record.billing_mode === 'tiered_expr' && record.billing_expr) {
    return {
      isDynamicPricing: true,
      displayCurrency,
      billingExpr: record.billing_expr,
      usedGroup,
      usedGroupRatio,
    };
  }

  // 2.5 视频计费矩阵：实收由「分辨率 × 输入是否含视频」查表决定，与 model_ratio 无关。
  // 不短路的话定价页会展示那个预扣锚点（480p 实际 ¥46 却显示 ¥51），还会多出一个
  // 对视频模型毫无意义的「输出价格」。见 docs/video-billing-matrix-design.md §2.6。
  if (record.video_pricing?.mode) {
    // 套餐内价：扣费侧把矩阵算出的 quota 同样乘权益折扣换成算力点，这里不给的话，
    // 被套餐覆盖的视频模型只显示原价，页面和账单对不上。按分组折后价逐格换算，
    // 取区间与货币价同口径；按次一次调用结算一次，ceil。
    const perCall = record.video_pricing.mode === 'per_call';
    const matrixPrices =
      record.video_pricing.mode === 'per_image'
        ? (flattenPerImagePricing(record.video_pricing, usedGroupRatio)?.tiers || [])
        : flattenVideoMatrix(record.video_pricing, usedGroupRatio);
    const entPoints = matrixPrices
      .map((r) =>
        entitlementPointsForCny(
          r.priceCNY,
          entitlementCoverage,
          quotaPerComputePoint,
          getQuotaPerYuan(),
        ),
      )
      .filter((p) => p !== null)
      .map((p) => (perCall ? Math.ceil(p) : p));
    return {
      isVideoMatrix: true,
      displayCurrency,
      videoPricing: record.video_pricing,
      entitlementRange: entPoints.length
        ? { lo: Math.min(...entPoints), hi: Math.max(...entPoints) }
        : null,
      usedGroup,
      usedGroupRatio,
    };
  }

  // 3. 根据计费类型计算价格
  if (record.quota_type === 0) {
    // 按量计费
    const isTokensDisplay = quotaDisplayType === 'TOKENS';
    const inputRatioPriceCNY = record.model_ratio * usedGroupRatio;
    // 价格一律按每 1M token 计。曾经有个 K/M 切换开关，切完只是把同一个数字挪个
    // 小数点，对判断"贵不贵"没有帮助，已下线。
    const unitDivisor = 1;
    const unitLabel = 'M';
    const hasRatioValue = (value) =>
      value !== undefined &&
      value !== null &&
      value !== '' &&
      Number.isFinite(Number(value));

    const formatRatio = (value) =>
      hasRatioValue(value) ? Number(Number(value).toFixed(6)) : null;

    if (isTokensDisplay) {
      return {
        inputRatio: formatRatio(record.model_ratio),
        completionRatio: formatRatio(record.completion_ratio),
        cacheRatio: formatRatio(effectiveCacheRatio),
        createCacheRatio: formatRatio(effectiveCreateCacheRatio),
        imageRatio: formatRatio(effectiveImageRatio),
        audioInputRatio: formatRatio(effectiveAudioRatio),
        audioOutputRatio: formatRatio(effectiveAudioCompletionRatio),
        isPerToken: true,
        isTokensDisplay: true,
        usedGroup,
        usedGroupRatio,
      };
    }

    const formatTokenPrice = (priceCNY) => {
      const rawDisplayPrice = displayPrice(priceCNY, 12);
      const symbol = rawDisplayPrice.replace(/[-\d.,\s]/g, '');
      const numericPrice =
        Number(rawDisplayPrice.replace(/[^0-9.-]/g, '')) / unitDivisor;
      return `${symbol}${formatPriceWithCeiling(numericPrice, precision)}`;
    };

    const inputPrice = formatTokenPrice(inputRatioPriceCNY);
    const audioInputPrice = hasRatioValue(effectiveAudioRatio)
      ? formatTokenPrice(inputRatioPriceCNY * effectiveAudioRatio)
      : null;

    // 积分价：仅当积分启用且该模型实际使用的分组在白名单时，按 quota unit 换算积分数。
    // 返回原始数值不取整——渲染点统一格式化：(0,1) 显示「<1 积分」（结算每笔至少烧
    // 1 积分，floor 成 0 会造成免费假象），≥1 floor 取整（积分不显示小数）
    // 模型这层只在后端启用了渠道白名单时才生效（pointsEnabledModels 非 null），
    // 否则维持只看分组的旧口径。
    const modelAllowsPoints =
      !Array.isArray(pointsEnabledModels) ||
      pointsEnabledModels.includes(record.model_name);
    const cnyToPoints = (cny) =>
      pointsEnabled &&
      quotaPerPoint > 0 &&
      Array.isArray(pointsEnabledGroups) &&
      pointsEnabledGroups.includes(usedGroup) &&
      modelAllowsPoints
        ? (cny * getQuotaPerYuan()) / quotaPerPoint / unitDivisor
        : null;
    // 套餐内价：与 cnyToPoints 同构，只是多乘一个权益折扣。
    // 折扣作用在消耗侧（与后端 pointsNeeded 一致）：×0.5 就是同样的调用只烧一半点数。
    const cnyToEntitlementPoints = (cny) => {
      const p = entitlementPointsForCny(
        cny,
        entitlementCoverage,
        quotaPerComputePoint,
        getQuotaPerYuan(),
      );
      return p === null ? null : p / unitDivisor;
    };
    // 各价格项的人民币单价，积分价与套餐内价都从这一张表映射出来。
    // 分开各写一份的话，加一个价格项就得记得改两处——套餐内价当初就只抄了
    // 前三项，带图片 / 音频倍率的模型因此少了套餐内价行。
    const componentCNY = {
      input: inputRatioPriceCNY,
      completion: inputRatioPriceCNY * effectiveCompletionRatio,
      cache: hasRatioValue(effectiveCacheRatio)
        ? inputRatioPriceCNY * effectiveCacheRatio
        : null,
      'create-cache': hasRatioValue(effectiveCreateCacheRatio)
        ? inputRatioPriceCNY * effectiveCreateCacheRatio
        : null,
      image: hasRatioValue(effectiveImageRatio)
        ? inputRatioPriceCNY * effectiveImageRatio
        : null,
      'audio-input': hasRatioValue(effectiveAudioRatio)
        ? inputRatioPriceCNY * effectiveAudioRatio
        : null,
      'audio-output':
        hasRatioValue(effectiveAudioRatio) &&
        hasRatioValue(effectiveAudioCompletionRatio)
          ? inputRatioPriceCNY *
            effectiveAudioRatio *
            effectiveAudioCompletionRatio
          : null,
    };
    const mapComponents = (convert) =>
      Object.fromEntries(
        Object.entries(componentCNY).map(([key, cny]) => [
          key,
          cny === null ? null : convert(cny),
        ]),
      );
    const pointsMap = mapComponents(cnyToPoints);
    const entitlementMap = mapComponents(cnyToEntitlementPoints);

    return {
      inputPrice,
      // 折前价：少乘一个 usedGroupRatio。只给输入/输出出对比价——缓存、图片、音频
      // 那几项同样是折后价，但每行都划一道会把价格区挤成一团，顶部的折扣标签统管全部。
      originalInputPrice:
        usedGroupRatio < 1 ? formatTokenPrice(record.model_ratio) : null,
      originalCompletionPrice:
        usedGroupRatio < 1
          ? formatTokenPrice(record.model_ratio * effectiveCompletionRatio)
          : null,
      points: pointsMap,
      entitlement: entitlementMap,
      completionPrice: formatTokenPrice(
        inputRatioPriceCNY * effectiveCompletionRatio,
      ),
      cachePrice: hasRatioValue(effectiveCacheRatio)
        ? formatTokenPrice(inputRatioPriceCNY * effectiveCacheRatio)
        : null,
      createCachePrice: hasRatioValue(effectiveCreateCacheRatio)
        ? formatTokenPrice(inputRatioPriceCNY * effectiveCreateCacheRatio)
        : null,
      imagePrice: hasRatioValue(effectiveImageRatio)
        ? formatTokenPrice(inputRatioPriceCNY * effectiveImageRatio)
        : null,
      audioInputPrice,
      audioOutputPrice:
        audioInputPrice && hasRatioValue(effectiveAudioCompletionRatio)
          ? formatTokenPrice(
              inputRatioPriceCNY *
                effectiveAudioRatio *
                effectiveAudioCompletionRatio,
            )
          : null,
      unitLabel,
      isPerToken: true,
      isTokensDisplay: false,
      usedGroup,
      usedGroupRatio,
    };
  }

  if (record.quota_type === 1) {
    // 按次计费
    const formatPerCall = (cny) => {
      const raw = displayPrice(cny, 12);
      const symbol = raw.replace(/[-\d.,\s]/g, '');
      const numeric = Number(raw.replace(/[^0-9.-]/g, ''));
      return `${symbol}${formatPriceWithCeiling(numeric, precision)}`;
    };
    const basePriceCNY = parseFloat(record.model_price);
    const priceCNY = basePriceCNY * usedGroupRatio;

    return {
      price: formatPerCall(priceCNY),
      // 折前价：少乘一个分组倍率，口径同按量计费的 originalInputPrice。
      // 自建的媒体类模型几乎全是按次计费，也正是折扣力度最大的一批（5 折），
      // 漏了这一项的结果是打折最狠的模型反而看不到划线原价。
      originalPrice: usedGroupRatio < 1 ? formatPerCall(basePriceCNY) : null,
      points: {
        // 按次价 ceil：一次调用一次结算，实际就烧 ceil(积分价) 个整积分，
        // ceil 显示的即真实扣费（floor 会把不足 1 积分的按次价显示成免费）
        fixed:
          pointsEnabled &&
          quotaPerPoint > 0 &&
          Array.isArray(pointsEnabledGroups) &&
          pointsEnabledGroups.includes(usedGroup)
            ? Math.ceil((priceCNY * getQuotaPerYuan()) / quotaPerPoint)
            : null,
      },
      entitlement: {
        // 同样 ceil，理由与积分那行一致：按次模型一次调用一次结算
        fixed: (() => {
          const p = entitlementPointsForCny(
            priceCNY,
            entitlementCoverage,
            quotaPerComputePoint,
            getQuotaPerYuan(),
          );
          return p === null ? null : Math.ceil(p);
        })(),
      },
      isPerToken: false,
      isTokensDisplay: false,
      usedGroup,
      usedGroupRatio,
    };
  }

  // 未知计费类型，返回占位信息
  return {
    price: '-',
    isPerToken: false,
    isTokensDisplay: false,
    usedGroup,
    usedGroupRatio,
  };
};

export const getModelPriceItems = (priceData, t, quotaDisplayType = 'CNY') => {
  if (priceData.priceUnavailable) {
    return [
      {
        key: 'unavailable',
        label: t('价格不可用'),
        value: t('未配置全局模型源汇率'),
      },
    ];
  }
  // 套餐内价：与 appendPoints 同构，追加在每个货币价格行之后。
  //
  // 刻意不把它抬成主价：算力点烧完就按原价扣，把原价降级成副信息，恰恰是在用户
  // 最需要知道「超出套餐后要花多少钱」的时候把它弱化了。而且积分与算力点同为
  // 抵扣物，地位平等，同一个列表里不该一个当主价一个当副价。
  const appendEntitlement = (items) => {
    const em = priceData.entitlement;
    if (!em) return items;
    const out = [];
    items.forEach((item) => {
      out.push(item);
      const p = em[item.key];
      if (p !== null && p !== undefined) {
        const n = Number(p);
        // 与积分同一套取整口径：(0,1) 显示「<1」防免费假象——结算每笔至少烧 1 点
        const text = n > 0 && n < 1 ? '<1' : Math.floor(n).toLocaleString();
        out.push({
          key: `${item.key}-entitlement`,
          label: t('套餐内'),
          value: `${text} ${t('算力点')}`,
          suffix: item.suffix,
          isEntitlement: true,
        });
      }
    });
    return out;
  };

  if (priceData.isDynamicPricing) {
    return [
      {
        key: 'dynamic',
        label: t('动态计费'),
        value: '',
        suffix: '',
        isDynamic: true,
      },
    ];
  }

  if (priceData.isVideoMatrix) {
    return [
      {
        key: 'video-matrix',
        label: t('场景计费'),
        value: '',
        suffix: '',
        isVideoMatrix: true,
      },
    ];
  }

  if (priceData.isPerToken) {
    if (quotaDisplayType === 'TOKENS' || priceData.isTokensDisplay) {
      return [
        {
          key: 'input-ratio',
          label: t('输入倍率'),
          value: priceData.inputRatio,
          suffix: 'x',
        },
        {
          key: 'completion-ratio',
          label: t('补全倍率'),
          value: priceData.completionRatio,
          suffix: 'x',
        },
        {
          key: 'cache-ratio',
          label: t('缓存命中倍率'),
          value: priceData.cacheRatio,
          suffix: 'x',
        },
        {
          key: 'create-cache-ratio',
          label: t('缓存创建倍率'),
          value: priceData.createCacheRatio,
          suffix: 'x',
        },
        {
          key: 'image-ratio',
          label: t('图片输入倍率'),
          value: priceData.imageRatio,
          suffix: 'x',
        },
        {
          key: 'audio-input-ratio',
          label: t('音频输入倍率'),
          value: priceData.audioInputRatio,
          suffix: 'x',
        },
        {
          key: 'audio-output-ratio',
          label: t('音频补全倍率'),
          value: priceData.audioOutputRatio,
          suffix: 'x',
        },
      ].filter(
        (item) =>
          item.value !== null && item.value !== undefined && item.value !== '',
      );
    }

    const unitSuffix = ` / 1${priceData.unitLabel} Tokens`;
    return appendEntitlement([
      {
        key: 'input',
        label: t('输入价格'),
        value: priceData.inputPrice,
        suffix: unitSuffix,
        // 折前价，仅输入/输出两项给。缓存、图片、音频同样是折后价，但逐行划线
        // 会把价格区挤成一团——折扣力度由模型名旁的标签统一表达。
        originalValue: priceData.originalInputPrice,
      },
      {
        key: 'completion',
        label: t('输出价格'),
        value: priceData.completionPrice,
        suffix: unitSuffix,
        originalValue: priceData.originalCompletionPrice,
      },
      {
        key: 'cache',
        label: t('缓存命中价格'),
        value: priceData.cachePrice,
        suffix: unitSuffix,
      },
      {
        key: 'create-cache',
        label: t('缓存创建价格'),
        value: priceData.createCachePrice,
        suffix: unitSuffix,
      },
      {
        key: 'image',
        label: t('图片输入价格'),
        value: priceData.imagePrice,
        suffix: unitSuffix,
      },
      {
        key: 'audio-input',
        label: t('音频输入价格'),
        value: priceData.audioInputPrice,
        suffix: unitSuffix,
      },
      {
        key: 'audio-output',
        label: t('音频输出价格'),
        value: priceData.audioOutputPrice,
        suffix: unitSuffix,
      },
    ]).filter(
      (item) =>
        item.value !== null && item.value !== undefined && item.value !== '',
    );
  }

  return appendEntitlement(
    [
      {
        key: 'fixed',
        label: t('模型价格'),
        value: priceData.price,
        suffix: ` / ${t('次')}`,
        originalValue: priceData.originalPrice,
      },
    ].filter(
      (item) =>
        item.value !== null && item.value !== undefined && item.value !== '',
    ),
  );
};

// 格式化动态计费摘要（用于卡片视图，与 formatPriceInfo 风格统一）
export const formatDynamicPriceSummary = (
  billingExpr,
  t,
  groupRatio = 1,
  fx = 0,
  displayCurrency,
) => {
  if (!billingExpr)
    return (
      <span style={{ color: 'var(--semi-color-text-1)' }}>{t('动态计费')}</span>
    );

  const { symbol, ratePerCny } =
    displayCurrency ?? getModelPricingCurrencyConfig();

  const gr = groupRatio || 1;
  // v1 表达式是历史美元口径（后端已拒绝结算），这里的系数先按汇率折成人民币，
  // 只保证展示数字与历史价格一致；v2 的系数本身已是 ¥/百万 tokens。
  const exprPriceScale = getExprPriceScale(billingExpr);
  const exprBody = stripStringLiterals(billingExpr);
  const tiers = parseTiersFromExpr(billingExpr, fx);
  const tierCount = tiers.length;
  const indivisible = tierCount === 0 || tiers.some((tier) => tier.indivisible);
  const headlineTier = selectHeadlineTier(tiers);
  const varLabels = indivisible
    ? []
    : BILLING_PRICING_VARS.filter(
        ({ field }) => headlineTier?.[field] !== undefined,
      );
  const hasServiceTierCondition = tiers.some((tier) =>
    (tier.conditions || []).some((cond) => cond.var === 'st'),
  );

  const hasTimeCondition = /\b(?:hour|minute|weekday|month|day)\(/.test(
    exprBody,
  );
  const hasRequestCondition = /\b(?:param|header)\(/.test(exprBody);

  const tags = [];
  if (tierCount > 1) tags.push(`${tierCount}${t('档')}`);
  if (hasTimeCondition) tags.push(t('含时间条件'));
  if (hasRequestCondition) tags.push(t('含请求条件'));
  if (hasServiceTierCondition) tags.push(t('含服务档位'));

  const unitSuffix = ' / 1M Tokens';
  const lineStyle = { color: 'var(--semi-color-text-1)' };

  return (
    <>
      {varLabels.map(({ field, label, unit }) => (
        <span key={field} style={lineStyle}>
          {`${t(label)} ${symbol}${formatPriceWithCeiling(headlineTier[field] * exprPriceScale * gr * ratePerCny, field === 'cacheStoragePrice' ? 3 : 2)}${unit ? `${unit.slice(1)}` : unitSuffix}`}
        </span>
      ))}
      {indivisible && <span style={lineStyle}>{t('单价不可拆分')}</span>}
      {(tags.length > 0 || (!indivisible && varLabels.length === 0)) && (
        <span style={{ display: 'flex', gap: 4, flexWrap: 'wrap' }}>
          <span
            style={{
              display: 'inline-block',
              padding: '1px 6px',
              borderRadius: 4,
              fontSize: 11,
              background: 'var(--semi-color-warning-light-default)',
              color: 'var(--semi-color-warning)',
            }}
          >
            {t('动态计费')}
          </span>
          {tags.map((tag) => (
            <span
              key={tag}
              style={{
                display: 'inline-block',
                padding: '1px 6px',
                borderRadius: 4,
                fontSize: 11,
                background: 'var(--semi-color-fill-1)',
                color: 'var(--semi-color-text-2)',
              }}
            >
              {tag}
            </span>
          ))}
        </span>
      )}
    </>
  );
};

// 矩阵的纯计算部分拆到 ./videoMatrix，好让手机端直接复用而不是抄一份
// （utils.jsx 会传染桌面依赖、在 mobile 侧被整模块 shim 掉）。
//
// 见文件头 import：formatVideoMatrixSummary 要调 flattenVideoMatrix，理由同上。
export {
  videoResolutionRank,
  videoSecondsRank,
  flattenVideoMatrix,
  flattenPerImagePricing,
  perImagePriceRange,
  perImagePixelRangeLabel,
  VIDEO_PER_SECOND_COLUMN,
};

/**
 * 卡片/表格视图的紧凑摘要：矩阵有多格，列表里放不下，显示价格区间。
 * 详细的逐格价目在详情弹窗里（VideoMatrixBreakdown）。
 */
export const formatVideoMatrixSummary = (priceData, t, displayCurrency) => {
  if (priceData?.videoPricing?.mode === 'per_image') {
    const range = perImagePriceRange(
      priceData.videoPricing,
      priceData.usedGroupRatio,
    );
    if (!range) {
      return (
        <span style={{ color: 'var(--semi-color-text-1)' }}>{t('场景计费')}</span>
      );
    }
    const { symbol, ratePerCny } =
      displayCurrency ?? getModelPricingCurrencyConfig();
    const fmt = (v) => `${symbol}${Number((v * ratePerCny).toFixed(2))}`;
    const priceText =
      range.lo === range.hi ? fmt(range.lo) : `${fmt(range.lo)} ~ ${fmt(range.hi)}`;
    const originalText =
      range.originalLo !== null && range.originalHi !== null
        ? range.originalLo === range.originalHi
          ? fmt(range.originalLo)
          : `${fmt(range.originalLo)} ~ ${fmt(range.originalHi)}`
        : null;
    return (
      <span style={{ color: 'var(--semi-color-text-1)' }}>
        {originalText && (
          <span className='mr-1 font-normal text-gray-400 line-through'>
            {originalText}
          </span>
        )}
        {priceText} / {t('张')} · {range.tierCount} {t('档')}
        {range.inputImagePrice != null &&
          ` · ${t('参考图')} ${fmt(range.inputImagePrice)}/${t('张')}`}
      </span>
    );
  }
  const rows = flattenVideoMatrix(
    priceData?.videoPricing,
    priceData?.usedGroupRatio,
  );
  if (!rows.length) {
    return (
      <span style={{ color: 'var(--semi-color-text-1)' }}>{t('场景计费')}</span>
    );
  }

  const { symbol, ratePerCny } =
    displayCurrency ?? getModelPricingCurrencyConfig();
  const prices = rows.map((r) => r.priceCNY * ratePerCny);
  const lo = Math.min(...prices);
  const hi = Math.max(...prices);
  const fmt = (v) => `${symbol}${Number(v.toFixed(2))}`;
  const range = (vals) => {
    const a = Math.min(...vals);
    const b = Math.max(...vals);
    return a === b ? fmt(a) : `${fmt(a)} ~ ${fmt(b)}`;
  };
  // 折前区间：与按量/按次两条路同口径，仅在有折扣时给。矩阵模型此前只显示一个
  // 折后区间，同一个模型打没打折、打了多少，用户在这一行完全看不出来。
  const originals = rows
    .map((r) => r.originalPriceCNY)
    .filter((v) => v !== null && v !== undefined);
  const originalText =
    originals.length === rows.length && rows.length > 0
      ? range(originals.map((v) => v * ratePerCny))
      : null;
  const mode = priceData.videoPricing.mode;
  // 单位必须跟着 mode 走：per_second 的数是「每秒」单价，标成「/次」会让用户
  // 以为 10 秒的片子和 1 秒一个价
  const unit =
    mode === 'token'
      ? ' / 1M tokens'
      : mode === 'per_second'
        ? ` / ${t('秒')}`
        : ` / ${t('次')}`;

  return (
    <>
      <span style={{ color: 'var(--semi-color-text-1)' }}>
        {originalText && (
          <span className='mr-1 font-normal text-gray-400 line-through'>
            {originalText}
          </span>
        )}
        {lo === hi ? fmt(lo) : `${fmt(lo)} ~ ${fmt(hi)}`}
        {unit}
      </span>
      <span
        style={{
          display: 'inline-block',
          marginLeft: 6,
          padding: '1px 6px',
          borderRadius: 4,
          fontSize: 11,
          background: 'var(--semi-color-fill-1)',
          color: 'var(--semi-color-text-2)',
        }}
      >
        {t('{{count}} 档', { count: rows.length })}
      </span>
      {priceData.entitlementRange && (
        <span
          style={{
            display: 'block',
            color: 'var(--semi-color-text-2)',
            fontSize: 12,
          }}
        >
          {t('套餐内')}{' '}
          {(() => {
            const { lo: elo, hi: ehi } = priceData.entitlementRange;
            const f = (v) => formatVideoEntitlementPoints(v, mode);
            return elo === ehi ? f(elo) : `${f(elo)} ~ ${f(ehi)}`;
          })()}{' '}
          {t('算力点')}
          {unit}
        </span>
      )}
    </>
  );
};

// 格式化价格信息（用于卡片视图）
export const formatPriceInfo = (priceData, t, quotaDisplayType = 'CNY') => {
  const items = getModelPriceItems(priceData, t, quotaDisplayType);
  return (
    <>
      {items.map((item) => (
        <span key={item.key} style={{ color: 'var(--semi-color-text-1)' }}>
          {item.label}{' '}
          {item.originalValue && (
            <span
              style={{
                color: 'var(--semi-color-text-2)',
                textDecoration: 'line-through',
                marginRight: 4,
              }}
            >
              {item.originalValue}
            </span>
          )}
          {item.value}
          {item.suffix}
        </span>
      ))}
    </>
  );
};

// -------------------------------
// CardPro 分页配置函数
// 用于创建 CardPro 的 paginationArea 配置
export const createCardProPagination = ({
  currentPage,
  pageSize,
  total,
  onPageChange,
  onPageSizeChange,
  isMobile = false,
  pageSizeOpts = [10, 20, 50, 100],
  showSizeChanger = true,
  t = (key) => key,
}) => {
  if (!total || total <= 0) return null;

  const start = (currentPage - 1) * pageSize + 1;
  const end = Math.min(currentPage * pageSize, total);
  const totalText = `${t('显示第')} ${start} ${t('条 - 第')} ${end} ${t('条，共')} ${total} ${t('条')}`;

  return (
    <>
      {/* 桌面端左侧总数信息 */}
      {!isMobile && (
        <span
          className='text-sm select-none'
          style={{ color: 'var(--semi-color-text-2)' }}
        >
          {totalText}
        </span>
      )}

      {/* 右侧分页控件 */}
      <Pagination
        currentPage={currentPage}
        pageSize={pageSize}
        total={total}
        pageSizeOpts={pageSizeOpts}
        showSizeChanger={showSizeChanger}
        onPageSizeChange={onPageSizeChange}
        onPageChange={onPageChange}
        size={isMobile ? 'small' : 'default'}
        showQuickJumper={isMobile}
        showTotal
      />
    </>
  );
};

// 模型定价筛选条件默认值
const DEFAULT_PRICING_FILTERS = {
  search: '',
  viewMode: 'card',
  filterGroup: 'all',
  filterPointsOnly: false,
  filterEntitlementOnly: false,
  filterQuotaType: 'all',
  filterEndpointType: 'all',
  filterVendor: 'all',
  filterTag: 'all',
  filterCapability: 'all',
  currentPage: 1,
};

// 重置模型定价筛选条件
export const resetPricingFilters = ({
  handleChange,
  setViewMode,
  setFilterPointsOnly,
  setFilterEntitlementOnly,
  setFilterGroup,
  setFilterQuotaType,
  setFilterEndpointType,
  setFilterVendor,
  setFilterTag,
  setFilterCapability,
  setCurrentPage,
}) => {
  handleChange?.(DEFAULT_PRICING_FILTERS.search);
  setViewMode?.(DEFAULT_PRICING_FILTERS.viewMode);
  setFilterPointsOnly?.(DEFAULT_PRICING_FILTERS.filterPointsOnly);
  setFilterEntitlementOnly?.(DEFAULT_PRICING_FILTERS.filterEntitlementOnly);
  setFilterGroup?.(DEFAULT_PRICING_FILTERS.filterGroup);
  setFilterQuotaType?.(DEFAULT_PRICING_FILTERS.filterQuotaType);
  setFilterEndpointType?.(DEFAULT_PRICING_FILTERS.filterEndpointType);
  setFilterVendor?.(DEFAULT_PRICING_FILTERS.filterVendor);
  setFilterTag?.(DEFAULT_PRICING_FILTERS.filterTag);
  setFilterCapability?.(DEFAULT_PRICING_FILTERS.filterCapability);
  setCurrentPage?.(DEFAULT_PRICING_FILTERS.currentPage);
};

/**
 * 该模型在「当前分组」下是否真的能用积分抵扣。
 *
 * priceData.points 永远是个对象（键在、值可能全是 null），直接判真值会把
 * 「分组不在积分白名单」的模型也标成可用。这里按「有没有任何一个非空值」判断。
 */
export const hasPointDeduction = (priceData) => {
  const pm = priceData?.points;
  if (!pm || typeof pm !== 'object') return false;
  return Object.values(pm).some((v) => v !== null && v !== undefined);
};

/**
 * 「今天」的结束时刻 = 今天 23:59:59（本地时区，秒级）。
 *
 * 为什么不用 `now + 3600`（上游 v1.0 前端的写法）：
 *   · 界面会把结束时间显示成未来（22:10 打开显示 23:10），像"包含未来时段"；
 *   · 与看板「今天」预设（原本 end = now）给出两个不同的值，同一概念两套答案；
 *   · end 按秒变化，任何缓存的 key 都永不重复。
 * 取当天末尾后语义与"今天"一致，同一天内查询条件稳定。
 *
 * 后端是纯区间过滤（created_at >= start AND created_at <= end），没有"按 end 补零到
 * 未来时段"的逻辑，所以把 end 放到今天末尾不会让趋势图多出未来的空桶。
 */
export function getTodayEndTimestamp() {
  var now = new Date();
  now.setHours(23, 59, 59, 0);
  return Math.floor(now.getTime() / 1000);
}

/** 今天 00:00:00 ~ 23:59:59 的字符串区间（DatePicker 与接口共用格式）。 */
export function getTodayRangeStrings() {
  return {
    start_timestamp: timestamp2string(getTodayStartTimestamp()),
    end_timestamp: timestamp2string(getTodayEndTimestamp()),
  };
}
