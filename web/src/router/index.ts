import { createRouter, createWebHistory } from 'vue-router'
import { getSession } from '../api/client'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    {
      path: '/login',
      name: 'login',
      component: () => import('../views/LoginView.vue'),
    },
    {
      path: '/',
      component: () => import('../layouts/AdminLayout.vue'),
      redirect: '/dashboard',
      meta: { area: 'admin' },
      children: [
        { path: 'dashboard', name: 'dashboard', component: () => import('../views/DashboardView.vue'), meta: { title: 'Overview', area: 'admin' } },
        { path: 'channels', name: 'channels', component: () => import('../views/ChannelsView.vue'), meta: { title: 'Channels', area: 'admin' } },
        { path: 'model-routes', name: 'model-routes', component: () => import('../views/ModelRoutesView.vue'), meta: { title: 'Routes', area: 'admin' } },
        { path: 'tokens', name: 'tokens', component: () => import('../views/TokensView.vue'), meta: { title: 'API Key', area: 'admin' } },
        { path: 'logs', name: 'logs', component: () => import('../views/LogsView.vue'), meta: { title: 'Logs', area: 'admin' } },
        { path: 'settings', name: 'settings', component: () => import('../views/SettingsView.vue'), meta: { title: 'Settings', area: 'admin' } },
      ],
    },
  ],
})

// 会话为 httpOnly Cookie，前端无法同步读取，故用一次 /api/session 请求判定身份。
router.beforeEach(async (to) => {
  const isAdminArea = to.matched.some((r) => r.meta.area === 'admin')

  if (to.name === 'login') {
    const { role } = await getSession()
    if (role === 'admin') return { name: 'dashboard' }
    return true
  }
  if (isAdminArea) {
    const { role } = await getSession()
    return role === 'admin' ? true : { name: 'login', query: { redirect: to.fullPath } }
  }
  return true
})

// 部署后旧的懒加载 chunk 会随镜像更新而消失；已打开的页面再点导航会 import 失败。
// 这里自动整页重载一次以拿到新版入口，避免“点击没反应，手动刷新才正常”。
router.onError((error, to) => {
  const msg = String((error as any)?.message || error || '')
  if (!/dynamically imported module|Importing a module script failed|Failed to fetch/i.test(msg)) return
  const key = 'llmgate_reload_at'
  const last = Number(sessionStorage.getItem(key) || 0)
  if (Date.now() - last < 10_000) return
  sessionStorage.setItem(key, String(Date.now()))
  window.location.assign(to?.fullPath || window.location.href)
})

export default router