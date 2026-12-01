import { createRouter, createWebHashHistory } from 'vue-router'
import Login from '../views/Login.vue'
import Register from '../views/Register.vue'
import MainLayout from '../layouts/MainLayout.vue'
import Dashboard from '../views/Dashboard.vue'
import DiagnosisView from '../views/DiagnosisView.vue'
import InfoListView from '../views/InfoListView.vue'
import InfoDetailView from '../views/InfoDetailView.vue'
import OpsAssistantView from '../views/OpsAssistantView.vue'
import AutoExecutionView from '../views/AutoExecutionView.vue'
import AlertSettingsView from '../views/AlertSettingsView.vue'
import AISettingsView from '../views/AISettingsView.vue'

const router = createRouter({
  history: createWebHashHistory(import.meta.env.BASE_URL),
  routes: [
    {
      path: '/login',
      name: 'login',
      component: Login,
      meta: { public: true },
    },
    {
      path: '/register',
      name: 'register',
      component: Register,
      meta: { public: true },
    },
    {
      path: '/',
      component: MainLayout,
      redirect: '/dashboard',
      children: [
        {
          path: '/dashboard',
          name: 'dashboard',
          component: Dashboard,
          meta: { title: '总览' },
        },
        {
          path: '/diagnosis',
          name: 'diagnosis',
          component: DiagnosisView,
          meta: { title: '日志与诊断' },
        },
        {
          path: '/ops-assistant',
          name: 'ops-assistant',
          component: OpsAssistantView,
          meta: { title: '灵枢助手' },
        },
        {
          path: '/auto-execution',
          name: 'auto-execution',
          component: AutoExecutionView,
          meta: { title: '处置记录' },
        },
        {
          path: '/info-list',
          name: 'info-list',
          component: InfoListView,
          meta: { title: '告警中心' },
        },
        {
          path: '/info-list/:id',
          name: 'info-detail',
          component: InfoDetailView,
          meta: { title: '告警详情' },
        },
        {
          path: '/alert-settings',
          name: 'alert-settings',
          component: AlertSettingsView,
          meta: { title: '通知设置' },
        },
        {
          path: '/ai-settings',
          name: 'ai-settings',
          component: AISettingsView,
          meta: { title: 'AI 模型设置' },
        },
      ],
    },
  ],
})

router.beforeEach((to) => {
  const hasUser = Boolean(localStorage.getItem('user'))
  if (!to.meta?.public && !hasUser) {
    return { path: '/login' }
  }
  if ((to.path === '/login' || to.path === '/register') && hasUser) {
    return { path: '/dashboard' }
  }
  return true
})

export default router
