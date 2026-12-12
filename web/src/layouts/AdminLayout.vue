<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { logoutAdmin } from '../api/client'
import { SwitchButton } from '@element-plus/icons-vue'

const route = useRoute()
const router = useRouter()

const menus = [
  { path: '/dashboard', label: 'Overview', icon: 'Odometer' },
  { path: '/channels', label: 'Channels', icon: 'Connection' },
  { path: '/model-routes', label: 'Routes', icon: 'Share' },
  { path: '/tokens', label: 'API Key', icon: 'Key' },
  { path: '/logs', label: 'Logs', icon: 'Document' },
  { path: '/settings', label: 'Settings', icon: 'Setting' },
]

const active = computed(() => route.path)

async function logout() {
  await logoutAdmin()
  router.push('/login')
}
</script>

<template>
  <div class="layout">
    <header class="topbar">
      <div class="logo">
        <span class="logo-mark">LG</span>
        <span class="logo-text">LLMGATE</span>
      </div>
      <el-menu :default-active="active" mode="horizontal" router class="topmenu" :ellipsis="false">
        <el-menu-item v-for="m in menus" :key="m.path" :index="m.path">{{ m.label }}</el-menu-item>
      </el-menu>
      <div class="right">
        <span class="who">Admin</span>
        <el-button link type="danger" size="small" @click="logout">
          <el-icon><SwitchButton /></el-icon>&nbsp;Logout
        </el-button>
      </div>
    </header>
    <main class="main" :class="{ 'main-flush': route.name === 'channels' }">
      <div class="page">
        <router-view v-slot="{ Component }">
          <transition name="fade" mode="out-in">
            <component :is="Component" />
          </transition>
        </router-view>
      </div>
    </main>
  </div>
</template>

<style scoped>
.layout {
  min-height: 100vh;
  display: flex;
  flex-direction: column;
}
.topbar {
  height: 32px;
  background: var(--ll-card);
  border-bottom: 1px solid var(--ll-border);
  display: flex;
  align-items: center;
  padding: 0 16px;
  gap: 8px;
  position: sticky;
  top: 0;
  z-index: 20;
}
.logo {
  display: flex;
  align-items: center;
  gap: 8px;
  color: var(--ll-ink);
  margin-right: 12px;
  flex-shrink: 0;
}
.logo-mark {
  width: 20px;
  height: 20px;
  border-radius: 6px;
  background: linear-gradient(135deg, #e2e5ea, #b6bcc6);
  box-shadow: inset 0 0 0 1px rgba(255, 255, 255, .45), 0 0 0 1px rgba(0, 0, 0, .22);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-weight: 800;
  font-size: 10.5px;
  color: #1f2430;
}
.logo-text {
  font-size: 11.5px;
  font-weight: 700;
  white-space: nowrap;
}
.topmenu {
  flex: 1;
  min-width: 0;
  background: transparent;
  border-bottom: none;
  --el-menu-bg-color: transparent;
  --el-menu-text-color: var(--ll-muted);
  --el-menu-hover-text-color: var(--ll-ink);
  --el-menu-active-color: var(--el-color-primary);
  --el-menu-item-height: 32px;
  --el-menu-item-font-size: 11.5px;
}
.topmenu :deep(.el-menu-item) {
  border-bottom: 2px solid transparent;
}
.topmenu :deep(.el-menu-item:hover) {
  background: var(--ll-soft);
}
.topmenu :deep(.el-menu-item.is-active) {
  color: var(--el-color-primary);
  border-bottom: 2px solid var(--el-color-primary);
  background: transparent;
}
.m-label {
  margin-left: 6px;
}
.right {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-shrink: 0;
}
.who {
  color: var(--ll-muted);
  font-size: 11.5px;
}
.main {
  flex: 1;
  padding: 16px 24px;
  background: var(--ll-bg);
}
/* Channels 页需要占满主区域高度：去掉上下内边距（保留左右） */
.main.main-flush {
  padding-top: 0;
  padding-bottom: 0;
}
.page {
  width: 100%;
  max-width: 1400px;
  margin: 0 auto;
  min-width: 0;
}

@media (max-width: 900px) {
  .logo-text,
  .who {
    display: none;
  }
  .main {
    padding: 12px;
  }
}

@media (max-width: 720px) {
  .topbar {
    padding: 0 8px;
    gap: 4px;
  }
  .topmenu {
    overflow-x: auto;
    overflow-y: hidden;
    scrollbar-width: none;
  }
  .topmenu::-webkit-scrollbar {
    display: none;
  }
  .topmenu :deep(.el-menu-item) {
    padding: 0 9px;
  }
  .right {
    gap: 4px;
  }
  .right :deep(.el-button) {
    padding: 4px 2px;
  }
}
</style>