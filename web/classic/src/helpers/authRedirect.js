// 「被踢回登录页 → 登录后回到原来那页」用到的两个纯函数。
//
// 单独成文件而不是塞进 helpers/utils.jsx：那个文件引了 Semi / react-toastify 等桌面
// 依赖，手机端整模块替换成了 shims/classic-utils.jsx（见 mobile 的 vite.config.js
// SHIM_MAP）。放这里两端可以直接 import 同一份，不必在 shim 里再抄一遍抄到分叉——
// 与 ./priceFormat、./videoMatrix 的拆分理由相同。

// 会话过期跳登录时，把当前地址放进 query 带过去。
//
// **只能用 query，不能用 react-router 的 location.state**：这里是整页跳转
// (window.location.href)，state 是内存态，跳完就没了。
export const LOGIN_REDIRECT_PARAM = 'redirect';

// 校验回跳目标：只接受与当前站点同源的站内路径，并返回规范化后的相对地址。
//
// 不能只检查前缀：URLSearchParams 会把 %09 解码成真实制表符，而 URL 解析会先
// 移除制表符/换行，使 "/<Tab>/evil.com" 变成 "//evil.com"（站外）。必须交给
// URL 解析器，再比较 origin 是否仍是当前站点。
const HTTP_PROTOCOLS = new Set(['http:', 'https:']);

export const safeRedirectTarget = (value, baseOrigin) => {
  if (
    typeof value !== 'string' ||
    !value.startsWith('/') ||
    /[\u0000-\u001F\u007F]/.test(value)
  ) {
    return '';
  }

  const origin =
    baseOrigin || (typeof window !== 'undefined' ? window.location.origin : '');
  if (!origin) return '';

  try {
    const base = new URL(origin);
    if (!HTTP_PROTOCOLS.has(base.protocol)) return '';
    const target = new URL(value, base);
    if (target.origin !== base.origin) return '';
    // 点段规范化可能把 "/.//evil.com" 变成 "//evil.com"。这种 pathname 再交给
    // navigate()/location 时会被当成协议相对地址，必须再检查一次。
    if (!target.pathname.startsWith('/') || target.pathname.startsWith('//')) {
      return '';
    }
    return `${target.pathname}${target.search}${target.hash}`;
  } catch {
    return '';
  }
};

export const withLoginRedirect = (path, redirectTarget) => {
  const target = safeRedirectTarget(redirectTarget);
  if (!target) return path;
  const separator = path.includes('?') ? '&' : '?';
  return `${path}${separator}${LOGIN_REDIRECT_PARAM}=${encodeURIComponent(target)}`;
};

// 把浏览器绝对路径转成 react-router 的 navigate() 能吃的路径，即剥掉 basename。
//
// **手机端必须过这一道**：它的 router 是 createBrowserRouter(..., { basename: '/m' })，
// navigate() 收到的路径会被自动补上 /m。而 buildLoginUrl 存进 ?redirect= 的是
// window.location.pathname —— 那是含 basename 的完整浏览器路径（/m/console），
// 直接丢给 navigate() 就成了 /m/m/console。
//
// ?redirect= 里存完整路径是有意的：它是 URL 参数，语义上就该是一个浏览器能直接用的
// 地址（整页跳转、复制粘贴都成立）。basename 是 react-router 的私事，在消费端剥。
//
// 前缀必须后跟 / 或到头才算命中，否则 /mystuff 会被误剥成 ystuff。
export const toRouterPath = (target, basename) => {
  if (!target || !basename || basename === '/') return target;
  const base = basename.replace(/\/$/, '');
  if (target === base) return '/';
  if (target.startsWith(base + '/')) return target.slice(base.length);
  return target;
};

// 构造带回跳与过期标记的登录地址。loginPath 由调用方给：桌面端 /login，
// 手机端 /m/login（手机端本就在 /m 下，直接给终点省掉 mobile-router 的 UA 跳转）。
export const buildLoginUrl = (loginPath) => {
  const from = window.location.pathname + window.location.search;
  const params = new URLSearchParams({ expired: 'true' });
  // 首页不必回跳，登录后本来就落在那儿；带上只会让地址栏更长。
  if (from && from !== '/') {
    params.set(LOGIN_REDIRECT_PARAM, from);
  }
  return `${loginPath}?${params.toString()}`;
};

// OAuth 回跳目前统一落在桌面端的 /oauth/:provider（ provider 侧登记的 redirect_uri
// 不能随意变化），由回调页在成功后整页跳到手机端目标。桌面端与手机端路由有少量同名
// 页面，另有几个常用入口需要映射。
const MOBILE_OAUTH_FALLBACK_ROUTES = {
  '/pricing': '/models',
  '/console': '/',
};

const splitRouteSuffix = (target) => {
  const index = target.search(/[?#]/);
  if (index === -1) return [target, ''];
  return [target.slice(0, index), target.slice(index)];
};

// 判断一个已在浏览器中使用的回跳目标是否属于手机端 /m 路由。
// 仍经过 safeRedirectTarget 校验，避免被篡改的 sessionStorage 值触发站外跳转。
export const isMobileAppPath = (value, basename = '/m') => {
  const target = safeRedirectTarget(value);
  if (!target) return false;
  const base = basename.replace(/\/$/, '');
  return target === base || target.startsWith(`${base}/`);
};

const toMobileOAuthPath = (pathname, suffix, basename) => {
  const base = basename.replace(/\/$/, '');
  if (pathname === base) return `${base}/${suffix}`;
  if (pathname.startsWith(`${base}/`)) return `${pathname}${suffix}`;
  const mapped = MOBILE_OAUTH_FALLBACK_ROUTES[pathname] || '/';
  return mapped === '/' ? `${base}/${suffix}` : `${base}${mapped}${suffix}`;
};

// 把 OAuth 成功后的目标转换成手机端浏览器可直接加载的地址。
//
// 手机端登录后要整页跳回 /m，不能继续使用桌面端的 react-router：
// - from 是手机端 AuthRoute 带过来的路由位置，直接补上 basename；
// - redirectTarget 是 ?redirect= 里的原始浏览器路径：已经是 /m/... 的原样保留，
//   桌面端的 /pricing 等入口映射到手机端对应页，其余未知路径回首页，避免落进
//   手机端不存在的 /m/xxx 路由。
export const buildMobileOAuthRedirectTarget = ({
  redirectTarget = '',
  from = null,
  basename = '/m',
} = {}) => {
  const base = basename.replace(/\/$/, '');
  if (from && typeof from.pathname === 'string') {
    // AuthRoute 带来的就是手机端路由（已剥掉 basename），直接补回 /m。
    const pathname = from.pathname.startsWith('/')
      ? from.pathname
      : `/${from.pathname}`;
    const suffix = `${from.search || ''}${from.hash || ''}`;
    if (pathname === base) {
      return `${base}/${suffix}`;
    }
    if (pathname.startsWith(`${base}/`)) {
      return `${pathname}${suffix}`;
    }
    return `${base}${pathname === '/' ? '/' : pathname}${suffix}`;
  }
  const safeTarget = safeRedirectTarget(redirectTarget);
  if (!safeTarget) return `${base}/`;
  const [pathname, suffix] = splitRouteSuffix(safeTarget);
  return toMobileOAuthPath(pathname, suffix, base);
};
