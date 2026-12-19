import { createApp } from 'vue'
import { createPinia } from 'pinia'

// Element Plus 组件/指令由 unplugin-vue-components 按需引入并自动带上样式。
// 这里仅补充「以 JS 调用」的反馈组件样式（模板里不会出现对应标签）。
import 'element-plus/es/components/message/style/css'
import 'element-plus/es/components/message-box/style/css'

// 纯白色主题：不再引入 Element Plus 深色变量，也不存在 html.dark 切换。
import App from './App.vue'
import router from './router'
import './style.css'

const app = createApp(App)
app.use(createPinia())
app.use(router)
app.mount('#app')