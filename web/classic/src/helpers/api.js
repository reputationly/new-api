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

import {
  getUserIdFromLocalStorage,
  handleUnauthorized,
  showError,
  formatMessageForAPI,
  isValidMessage,
} from './utils';
import { rememberOAuthRedirect } from './oauthRedirect';
import axios from 'axios';
import { MESSAGE_ROLES } from '../constants/playground.constants';

export let API = axios.create({
  baseURL: import.meta.env.VITE_REACT_APP_SERVER_URL
    ? import.meta.env.VITE_REACT_APP_SERVER_URL
    : '',
  headers: {
    'New-API-User': getUserIdFromLocalStorage(),
    'Cache-Control': 'no-store',
  },
});

function redirectToOAuthUrl(url, options = {}) {
  const { openInNewTab = false } = options;
  const targetUrl = typeof url === 'string' ? url : url.toString();

  if (openInNewTab) {
    window.open(targetUrl, '_blank');
    return;
  }

  window.location.assign(targetUrl);
}

// 响应成功后要跑的回调集合。由 apiCache 注册（渠道写操作要清共享缓存）。
//
// 用注册表而不是让调用方自己挂 axios 拦截器：拦截器挂在**实例**上，而登录后
// updateAPI() 会换掉实例 —— 挂在上面的东西全部失效。历史 bug 正是这么来的
// （401 处理一度只在首次创建的实例上生效）。所以拦截器本身放在 patchAPIInstance 里，
// 每个实例都重挂，业务方只往这张表里登记钩子。
const responseSuccessHooks = new Set();

export function addResponseSuccessHook(hook) {
  if (typeof hook === 'function') {
    responseSuccessHooks.add(hook);
  }
  return () => responseSuccessHooks.delete(hook);
}

function patchAPIInstance(instance) {
  const originalGet = instance.get.bind(instance);
  const inFlightGetRequests = new Map();

  const genKey = (url, config = {}) => {
    const params = config.params ? JSON.stringify(config.params) : '{}';
    return `${url}?${params}`;
  };

  instance.get = (url, config = {}) => {
    if (config?.disableDuplicate) {
      return originalGet(url, config);
    }

    const key = genKey(url, config);
    if (inFlightGetRequests.has(key)) {
      return inFlightGetRequests.get(key);
    }

    const reqPromise = originalGet(url, config).finally(() => {
      inFlightGetRequests.delete(key);
    });

    inFlightGetRequests.set(key, reqPromise);
    return reqPromise;
  };

  instance.interceptors.response.use(
    (response) => {
      // 钩子异常不能影响主流程：它们只做缓存失效这类副作用
      responseSuccessHooks.forEach((hook) => {
        try {
          hook(response);
        } catch (_) {
          // 忽略
        }
      });
      return response;
    },
    (error) => {
      // 401 = 会话过期，无条件先处理，**放在 skipErrorHandler 之前**。
      //
      // skipErrorHandler 的语义是「这次错误我自己渲染，别弹全局 toast」，不是「登录失效
      // 也别管」。原先 401 只在 showError 里处理，而体验区所有请求都带 skipErrorHandler
      // 并把 message 渲染成对话气泡——正好绕开了它。表现就是会话过期后页面看着还登着，
      // 生成时冒一句「无权进行此操作，未登录且未提供 access token」，用户不知道该干嘛。
      if (error.response?.status === 401) {
        handleUnauthorized();
        return Promise.reject(error);
      }
      // 如果请求配置中显式要求跳过全局错误处理，则不弹出默认错误提示
      if (error.config && error.config.skipErrorHandler) {
        return Promise.reject(error);
      }
      showError(error);
      return Promise.reject(error);
    },
  );
}

patchAPIInstance(API);

export function updateAPI() {
  API = axios.create({
    baseURL: import.meta.env.VITE_REACT_APP_SERVER_URL
      ? import.meta.env.VITE_REACT_APP_SERVER_URL
      : '',
    headers: {
      'New-API-User': getUserIdFromLocalStorage(),
      'Cache-Control': 'no-store',
    },
  });

  patchAPIInstance(API);
}

// playground

// 构建API请求负载
export const buildApiPayload = (
  messages,
  systemPrompt,
  inputs,
  parameterEnabled,
) => {
  const processedMessages = messages
    .filter(isValidMessage)
    .map(formatMessageForAPI)
    .filter(Boolean);

  // 如果有系统提示，插入到消息开头
  if (systemPrompt && systemPrompt.trim()) {
    processedMessages.unshift({
      role: MESSAGE_ROLES.SYSTEM,
      content: systemPrompt.trim(),
    });
  }

  const payload = {
    model: inputs.model,
    group: inputs.group,
    messages: processedMessages,
    stream: inputs.stream,
  };

  // 添加启用的参数
  const parameterMappings = {
    temperature: 'temperature',
    top_p: 'top_p',
    max_tokens: 'max_tokens',
    frequency_penalty: 'frequency_penalty',
    presence_penalty: 'presence_penalty',
    seed: 'seed',
  };

  Object.entries(parameterMappings).forEach(([key, param]) => {
    const enabled = parameterEnabled[key];
    const value = inputs[param];
    const hasValue = value !== undefined && value !== null;

    // seed 已移出「高级参数」,常驻可见:非空即下发,不再受 parameterEnabled 门控。
    // 后端 GeneralOpenAIRequest.Seed 是 *float64,必须发数字(字符串会被拒),故强制 Number。
    if (param === 'seed') {
      if (hasValue && value !== '') {
        const n = Number(value);
        if (!Number.isNaN(n)) {
          payload[param] = n;
        }
      }
      return;
    }

    if (!enabled) {
      return;
    }

    if (param === 'max_tokens') {
      if (typeof value === 'number') {
        payload[param] = value;
      }
      return;
    }

    if (hasValue) {
      payload[param] = value;
    }
  });

  return payload;
};

// 处理API错误响应
export const handleApiError = (error, response = null) => {
  const errorInfo = {
    error: error.message || '未知错误',
    timestamp: new Date().toISOString(),
    stack: error.stack,
  };

  if (response) {
    errorInfo.status = response.status;
    errorInfo.statusText = response.statusText;
  }

  if (error.message.includes('HTTP error')) {
    errorInfo.details = '服务器返回了错误状态码';
  } else if (error.message.includes('Failed to fetch')) {
    errorInfo.details = '网络连接失败或服务器无响应';
  }

  return errorInfo;
};

// 处理模型数据
export const processModelsData = (data, currentModel) => {
  const modelOptions = data.map((model) => ({
    label: model,
    value: model,
  }));

  const hasCurrentModel = modelOptions.some(
    (option) => option.value === currentModel,
  );
  const selectedModel =
    hasCurrentModel && modelOptions.length > 0
      ? currentModel
      : modelOptions[0]?.value;

  return { modelOptions, selectedModel };
};

// 处理分组数据
export const processGroupsData = (data, userGroup) => {
  let groupOptions = Object.entries(data).map(([group, info]) => ({
    label:
      info.desc.length > 20 ? info.desc.substring(0, 20) + '...' : info.desc,
    value: group,
    ratio: info.ratio,
    fullLabel: info.desc,
  }));

  if (groupOptions.length === 0) {
    groupOptions = [
      {
        label: '用户分组',
        value: '',
        ratio: 1,
      },
    ];
  } else if (userGroup) {
    const userGroupIndex = groupOptions.findIndex((g) => g.value === userGroup);
    if (userGroupIndex > -1) {
      const userGroupOption = groupOptions.splice(userGroupIndex, 1)[0];
      groupOptions.unshift(userGroupOption);
    }
  }

  return groupOptions;
};

// 原来components中的utils.js

async function fetchOAuthState() {
  let path = '/api/oauth/state?include_nonce=1';
  let affCode = localStorage.getItem('aff');
  if (affCode && affCode.length > 0) {
    path += `&aff=${affCode}`;
  }
  const res = await API.get(path);
  const { success, message, data } = res.data;
  if (!success) {
    showError(message);
    return null;
  }
  return {
    state: typeof data === 'string' ? data : data?.state || '',
    nonce: typeof data === 'object' && data ? data.nonce || '' : '',
  };
}

export async function getOAuthState() {
  const payload = await fetchOAuthState();
  return payload?.state || '';
}

async function logoutForOAuth() {
  try {
    await API.get('/api/user/logout', { skipErrorHandler: true });
  } catch (err) {}
  localStorage.removeItem('user');
  updateAPI();
}

async function prepareOAuthState(options = {}) {
  const { shouldLogout = false, redirectTarget = '' } = options;
  if (shouldLogout) {
    await logoutForOAuth();
  }
  const state = await getOAuthState();
  rememberOAuthRedirect(state, redirectTarget);
  return state;
}

async function prepareOAuthStateWithNonce(options = {}) {
  const { shouldLogout = false } = options;
  if (shouldLogout) {
    await logoutForOAuth();
  }
  return await fetchOAuthState();
}

export async function onDiscordOAuthClicked(client_id, options = {}) {
  const state = await prepareOAuthState(options);
  if (!state) return;
  const redirect_uri = `${window.location.origin}/oauth/discord`;
  const response_type = 'code';
  const scope = 'identify+openid';
  redirectToOAuthUrl(
    `https://discord.com/oauth2/authorize?client_id=${client_id}&redirect_uri=${redirect_uri}&response_type=${response_type}&scope=${scope}&state=${state}`,
  );
}

export async function onOIDCClicked(
  auth_url,
  client_id,
  openInNewTab = false,
  options = {},
) {
  const state = await prepareOAuthState(options);
  if (!state) return;
  const url = new URL(auth_url);
  url.searchParams.set('client_id', client_id);
  url.searchParams.set('redirect_uri', `${window.location.origin}/oauth/oidc`);
  url.searchParams.set('response_type', 'code');
  url.searchParams.set('scope', 'openid profile email');
  url.searchParams.set('state', state);
  redirectToOAuthUrl(url, { openInNewTab });
}

export async function onGitHubOAuthClicked(github_client_id, options = {}) {
  const state = await prepareOAuthState(options);
  if (!state) return;
  redirectToOAuthUrl(
    `https://github.com/login/oauth/authorize?client_id=${github_client_id}&state=${state}&scope=user:email`,
  );
}

export async function onLinuxDOOAuthClicked(
  linuxdo_client_id,
  options = { shouldLogout: false },
) {
  const state = await prepareOAuthState(options);
  if (!state) return;
  redirectToOAuthUrl(
    `https://connect.linux.do/oauth2/authorize?response_type=code&client_id=${linuxdo_client_id}&state=${state}`,
  );
}

/**
 * Initiate custom OAuth login
 * @param {Object} provider - Custom OAuth provider config from status API
 * @param {string} provider.slug - Provider slug (used for callback URL)
 * @param {string} provider.client_id - OAuth client ID
 * @param {string} provider.authorization_endpoint - Authorization URL
 * @param {string} provider.scopes - OAuth scopes (space-separated)
 * @param {Object} options - Options
 * @param {boolean} options.shouldLogout - Whether to logout first
 * @param {string} options.redirectTarget - Safe in-app path to land on after login
 */
export function buildCustomOAuthAuthorizationUrl(
  provider,
  { state, nonce, redirectUri },
) {
  if (
    !provider.authorization_endpoint?.startsWith('http://') &&
    !provider.authorization_endpoint?.startsWith('https://')
  ) {
    throw new Error(
      'OAuth 配置错误：授权端点必须是完整的 URL（以 http:// 或 https:// 开头）',
    );
  }

  const authUrl = new URL(provider.authorization_endpoint);
  authUrl.searchParams.set('client_id', provider.client_id);
  authUrl.searchParams.set('redirect_uri', redirectUri);
  authUrl.searchParams.set('response_type', 'code');
  authUrl.searchParams.set('scope', provider.scopes || 'openid profile email');
  authUrl.searchParams.set('state', state);
  if (provider.oidc) {
    authUrl.searchParams.set('nonce', nonce);
  }
  return authUrl;
}

export async function onCustomOAuthClicked(provider, options = {}) {
  const { shouldLogout = false, redirectTarget = '' } = options;
  const payload = await prepareOAuthStateWithNonce({ shouldLogout });
  if (!payload?.state) return;
  const { state, nonce } = payload;

  if (provider.oidc && !nonce) {
    showError('OIDC 登录初始化失败，请稍后重试');
    return;
  }

  try {
    const authUrl = buildCustomOAuthAuthorizationUrl(provider, {
      state,
      nonce,
      redirectUri: `${window.location.origin}/oauth/${provider.slug}`,
    });

    rememberOAuthRedirect(state, redirectTarget);
    redirectToOAuthUrl(authUrl);
  } catch (error) {
    console.error('Failed to initiate custom OAuth:', error);
    showError('OAuth 登录失败：' + (error.message || '未知错误'));
  }
}

let channelModels = undefined;
export async function loadChannelModels() {
  const res = await API.get('/api/models');
  const { success, data } = res.data;
  if (!success) {
    return;
  }
  channelModels = data;
  localStorage.setItem('channel_models', JSON.stringify(data));
}

export function getChannelModels(type) {
  if (channelModels !== undefined && type in channelModels) {
    if (!channelModels[type]) {
      return [];
    }
    return channelModels[type];
  }
  let models = localStorage.getItem('channel_models');
  if (!models) {
    return [];
  }
  channelModels = JSON.parse(models);
  if (type in channelModels) {
    return channelModels[type];
  }
  return [];
}
