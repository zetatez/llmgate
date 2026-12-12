import axios from 'axios'

// 管理端 API client：会话凭据为 httpOnly Cookie（不再用 localStorage）。
// 同源请求交给浏览器自动附带 Cookie，withCredentials 保障将来跨源（反代）场景。
export const adminApi = axios.create({
  baseURL: '/api/admin',
  withCredentials: true,
})

adminApi.interceptors.response.use(
  (res) => res,
  (err) => {
    if (err.response?.status === 401) {
      window.location.href = '/login'
    }
    return Promise.reject(err)
  },
)

// 登录：校验管理令牌并种下 httpOnly 会话 Cookie（令牌本身不进前端存储）。
export async function loginAdmin(token: string): Promise<boolean> {
  try {
    await axios.post(
      '/api/admin/login',
      {},
      { headers: { Authorization: `Bearer ${token}` }, withCredentials: true },
    )
    return true
  } catch {
    return false
  }
}

// 登出：清除 httpOnly 会话 Cookie。
export async function logoutAdmin(): Promise<void> {
  try {
    await axios.post('/api/admin/logout', {}, { withCredentials: true })
  } catch {
    /* 忽略，登出失败也要继续跳转 */
  }
}

type SessionRole = 'admin' | 'anonymous'

// 一次请求获取当前会话身份（供路由守卫判定，避免两次串行校验）。
export async function getSession(): Promise<{ role: SessionRole }> {
  try {
    const res = await fetch('/api/session', { credentials: 'same-origin' })
    if (!res.ok) return { role: 'anonymous' }
    const body = await res.json()
    return { role: (body?.role as SessionRole) || 'anonymous' }
  } catch {
    return { role: 'anonymous' }
  }
}
