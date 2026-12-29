import { describe, expect, it } from 'vitest';
import { routerMap } from '../SiderBar';

describe('侧边栏路由映射', () => {
  it('全局看板菜单拥有可跳转的路由', () => {
    expect(routerMap.bossDashboard).toBe('/console/global-dashboard');
  });

  it('兑换码入口保留内部 key redemption，但跳到统一积分管理页', () => {
    expect(routerMap.redemption).toBe('/console/points');
  });
});
