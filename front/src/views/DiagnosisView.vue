<template>
  <div class="app-page diagnosis-page">
    <section class="page-hero diagnosis-hero">
      <div>
        <div class="section-eyebrow">Project logs &amp; AI diagnosis</div>
        <h2>日志与诊断</h2>
        <p>支持普通日志文件、Docker 容器（<code>docker:容器名</code>）与 systemd 服务（<code>systemd:服务名</code>），随时实时查看项目日志并调用所选 AI 模型智能分析。</p>
      </div>
      <div class="hero-actions">
        <router-link to="/ai-settings" class="status-pill status-pill--info ai-source-pill">
          日志 AI：{{ currentDiagAILabel }}
        </router-link>
        <div class="status-pill status-pill--success">{{ activeMonitorCount }} 项监控中</div>
        <el-button type="primary" @click="showCreateForm = !showCreateForm">
          {{ showCreateForm ? '收起配置' : '新增项目日志监控' }}
        </el-button>
      </div>
    </section>

    <el-collapse-transition>
      <section v-show="showCreateForm" class="section-card diagnosis-create-card">
        <div class="section-header">
          <div>
            <div class="section-eyebrow">New log monitor</div>
            <h3>配置项目/组件日志源</h3>
            <p>若该服务器已在「总览」添加过系统监控，SSH 账号和密码可留空自动复用。</p>
          </div>
          <span class="step-badge">支持文件 / docker: / systemd:</span>
        </div>

        <el-alert
          v-if="errorMessage"
          :title="errorMessage"
          type="error"
          show-icon
          closable
          class="mb-5"
          @close="errorMessage = ''"
        >
          <template #default>
            <div class="text-sm">请检查 IP、SSH 凭据、日志路径和 sudo 权限后重试。</div>
          </template>
        </el-alert>

        <el-form :model="config" label-position="top">
          <div class="form-grid">
            <el-form-item label="服务器（可下拉选择已接入主机，或直接输入 IP:端口）" prop="serverIp">
              <el-select
                v-model="config.serverIp"
                filterable
                allow-create
                default-first-option
                clearable
                placeholder="选择已接入服务器，或输入 IP:端口"
                style="width: 100%"
                @change="invalidatePathVerification"
              >
                <el-option
                  v-for="srv in knownServerOptions"
                  :key="srv.serverIp"
                  :label="srv.label"
                  :value="srv.serverIp"
                />
              </el-select>
            </el-form-item>
            <el-form-item label="SSH 用户名（已接入可留空）">
              <el-input v-model="config.username" placeholder="留空自动复用已保存服务器凭据" clearable @input="invalidatePathVerification" />
            </el-form-item>
            <el-form-item label="SSH 密码（已接入或密钥登录可留空）">
              <el-input v-model="config.password" type="password" placeholder="留空自动复用" show-password @input="invalidatePathVerification" />
            </el-form-item>
            <el-form-item label="项目 / 组件名称" prop="component">
              <el-input v-model="config.component" placeholder="例如 Nginx / AstrBot / New-API" clearable @input="invalidatePathVerification" @blur="handleComponentChange" />
            </el-form-item>
            <el-form-item class="form-grid__wide" label="日志路径（支持 文件路径 / docker:容器名 / systemd:服务名）">
              <div class="path-field">
                <el-input v-model="config.logPath" placeholder="/var/log/nginx/error.log 或 docker:snowluma 或 systemd:astrbot（留空自动探测）" clearable @input="invalidatePathVerification">
                  <template #suffix>
                    <span v-if="isVerified" class="verified-label">已验证</span>
                  </template>
                </el-input>
                <el-button :loading="pathLoading" :disabled="!config.serverIp || !config.component" @click="handleComponentChange">
                  自动探测
                </el-button>
              </div>
            </el-form-item>
            <el-form-item class="form-grid__wide" label="读取权限">
              <div class="soft-panel privilege-row">
                <div>
                  <strong>使用 sudo 读取日志</strong>
                  <span>仅在普通账号无法读取目标日志或 journalctl 时启用。</span>
                </div>
                <el-switch v-model="config.useSudo" inline-prompt active-text="开" inactive-text="关" @change="handlePrivilegeToggle" />
              </div>
            </el-form-item>
          </div>
        </el-form>

        <div class="form-actions">
          <el-button @click="showCreateForm = false">取消</el-button>
          <el-button type="primary" :loading="loading" :disabled="loading || !config.serverIp || !config.component" @click="handleAddConfig">
            保存并开始监控
          </el-button>
        </div>
      </section>
    </el-collapse-transition>

    <section class="section-card">
      <div class="section-header">
        <div>
          <div class="section-eyebrow">Configured log targets</div>
          <h3>项目日志监控列表</h3>
          <p>共 {{ logMonitorList.length }} 项日志配置，{{ pausedMonitorCount }} 项已暂停。自动巡检内置 OTel/Drain 预筛与模板指纹去重，无新异常时不消耗 Token。</p>
        </div>
        <el-button :loading="listLoading" :disabled="loading" @click="fetchConfigs">刷新列表</el-button>
      </div>

      <div class="diagnosis-table-wrap">
        <el-table :data="logMonitorList" style="width: 100%" v-loading="listLoading">
          <el-table-column prop="serverIp" label="服务器" min-width="195">
            <template #default="{ row }">
              <div class="server-cell">
                <span class="server-dot"></span>
                <div>
                  <div v-if="row.serverAlias" class="font-semibold">{{ row.serverAlias }}</div>
                  <span class="mono-text">{{ row.serverIp }}</span>
                </div>
              </div>
            </template>
          </el-table-column>
          <el-table-column prop="component" label="项目 / 组件" min-width="130">
            <template #default="{ row }">
              <strong class="component-name">{{ row.component }}</strong>
            </template>
          </el-table-column>
          <el-table-column prop="configValue" label="日志源" min-width="250" show-overflow-tooltip>
            <template #default="{ row }">
              <code class="path-code">{{ row.configValue || '自动探测' }}</code>
            </template>
          </el-table-column>
          <el-table-column label="权限" width="100">
            <template #default="{ row }">
              <span class="status-pill" :class="row.useSudo ? 'status-pill--warning' : 'status-pill--info'">{{ row.useSudo ? 'sudo' : '普通' }}</span>
            </template>
          </el-table-column>
          <el-table-column label="状态" width="100">
            <template #default="{ row }">
              <span class="status-pill" :class="getMonitorStatusClass(row.isEnabled)">{{ Number(row.isEnabled) === 0 ? '已暂停' : '监控中' }}</span>
            </template>
          </el-table-column>
          <el-table-column label="操作" align="right" width="290" fixed="right">
            <template #default="{ row }">
              <div class="table-actions">
                <el-button link type="primary" @click="openLogDrawer(row)">查看日志</el-button>
                <el-button link type="success" @click="openLogDrawer(row, true)">AI 分析</el-button>
                <el-popconfirm
                  :title="Number(row.isEnabled) === 0 ? '确定要恢复该监控任务吗？' : '确定要暂停该监控任务吗？'"
                  confirm-button-text="确定"
                  cancel-button-text="取消"
                  @confirm="handleToggleStatus(row)"
                >
                  <template #reference>
                    <el-button link :type="Number(row.isEnabled) === 0 ? 'primary' : 'warning'">
                      {{ Number(row.isEnabled) === 0 ? '恢复' : '暂停' }}
                    </el-button>
                  </template>
                </el-popconfirm>
                <el-popconfirm
                  title="确定要删除该监控任务吗？"
                  confirm-button-text="确定"
                  cancel-button-text="取消"
                  @confirm="handleDelete(row.id)"
                >
                  <template #reference>
                    <el-button link type="danger">删除</el-button>
                  </template>
                </el-popconfirm>
              </div>
            </template>
          </el-table-column>
        </el-table>

        <div v-if="!logMonitorList.length && !listLoading" class="empty-state">
          <div class="empty-state__icon">⌁</div>
          <h4>还没有项目日志监控</h4>
          <p>新增一项文件、Docker 容器或 systemd 服务日志，即可随时在线查看并调用已配置的 AI 模型诊断根因。</p>
          <el-button type="primary" @click="showCreateForm = true">新增项目日志监控</el-button>
        </div>
      </div>
    </section>

    <el-drawer
      v-model="logDrawerVisible"
      size="min(920px, 94vw)"
      destroy-on-close
      class="log-viewer-drawer"
    >
      <template #header>
        <div class="drawer-head">
          <div>
            <h3>{{ activeRow?.component || '项目日志' }}</h3>
            <p class="mono-text">{{ formatServerLabel(activeRow?.serverIp, activeRow?.serverAlias) }} · {{ activeRow?.configValue }}</p>
          </div>
          <div class="drawer-actions">
            <el-select
              v-if="aiProviders.length"
              v-model="selectedProviderId"
              size="small"
              placeholder="选择分析 AI 源"
              style="width: 195px"
            >
              <el-option
                v-for="p in aiProviders"
                :key="p.id"
                :label="`${p.name} · ${p.model}`"
                :value="p.id"
              />
            </el-select>
            <el-select v-model="logLines" size="small" style="width: 105px" @change="loadLiveLogs">
              <el-option :value="100" label="最近 100 行" />
              <el-option :value="200" label="最近 200 行" />
              <el-option :value="400" label="最近 400 行" />
            </el-select>
            <el-input
              v-model="logKeyword"
              size="small"
              clearable
              placeholder="关键字过滤 (如 error|warn)"
              style="width: 175px"
              @keyup.enter="loadLiveLogs"
              @clear="loadLiveLogs"
            />
            <el-button size="small" :loading="logLoading" @click="loadLiveLogs">刷新日志</el-button>
            <el-button size="small" type="primary" :loading="aiAnalyzing" @click="runAiAnalysis">
              AI 日志分析
            </el-button>
          </div>
        </div>
      </template>

      <div class="drawer-body">
        <section v-if="aiResult" class="ai-result-card">
          <div class="ai-result-card__head">
            <strong>AI 诊断结论（{{ aiResult.modelUsed || currentDiagAILabel }}）</strong>
            <span class="status-pill" :class="riskClass(aiResult.riskLevel)">风险等级：{{ aiResult.riskLevel || '无' }}</span>
          </div>
          <p class="ai-summary"><strong>摘要：</strong>{{ aiResult.summary || '无异常' }}</p>
          <p v-if="aiResult.analysisResult && aiResult.analysisResult !== '无'" class="ai-detail">
            <strong>根因分析：</strong>{{ aiResult.analysisResult }}
          </p>
          <ul v-if="Array.isArray(aiResult.suggestedActions) && aiResult.suggestedActions.length" class="ai-actions">
            <li v-for="(step, idx) in aiResult.suggestedActions" :key="idx">{{ step }}</li>
          </ul>
        </section>

        <div v-loading="logLoading" class="terminal-log-box">
          <pre>{{ liveLogContent || (logLoading ? '正在通过 SSH 拉取最新日志...' : '（暂无日志输出或未命中过滤关键词）') }}</pre>
        </div>
      </div>
    </el-drawer>
  </div>
</template>

<script setup>
import { computed, ref, reactive, onMounted } from 'vue'
import { ElMessage } from 'element-plus'
import { getLogPath, addConfig, listConfigs, deleteConfig, updateConfigStatus, readProjectLogs, executeDiagnosis } from '../api/diagnosis'
import { getAISettings } from '../api/aiSettings'
import { formatServerLabel } from '../utils/serverAlias'

const config = reactive({
  serverIp: '',
  component: '',
  logPath: '',
  username: '',
  password: '',
  useSudo: false,
})

const isVerified = ref(false)
const pathLoading = ref(false)
const loading = ref(false)
const listLoading = ref(true)
const monitorList = ref([])
const errorMessage = ref('')
const showCreateForm = ref(false)

// Live log drawer state
const logDrawerVisible = ref(false)
const activeRow = ref(null)
const logLines = ref(200)
const logKeyword = ref('')
const logLoading = ref(false)
const liveLogContent = ref('')
const aiAnalyzing = ref(false)
const aiResult = ref(null)
const aiProviders = ref([])
const selectedProviderId = ref(0)
const defaultDiagModel = ref('')

const currentDiagAILabel = computed(() => {
  const active = aiProviders.value.find(p => p.isDiagnosisActive) || aiProviders.value[0]
  if (active) return `${active.name} · ${active.model}`
  return defaultDiagModel.value || '未配置（点此设置）'
})

const logMonitorList = computed(() => monitorList.value.filter(item => item?.configKey !== 'system_monitor'))
const knownServerOptions = computed(() => {
  const seen = new Map()
  monitorList.value.forEach(item => {
    const ip = String(item?.serverIp || '').trim()
    if (!ip || seen.has(ip)) return
    const alias = String(item?.serverAlias || '').trim()
    seen.set(ip, { serverIp: ip, alias, label: formatServerLabel(ip, alias) })
  })
  return Array.from(seen.values())
})
const activeMonitorCount = computed(() => logMonitorList.value.filter(item => Number(item?.isEnabled) !== 0).length)
const pausedMonitorCount = computed(() => logMonitorList.value.filter(item => Number(item?.isEnabled) === 0).length)

const getMonitorStatusClass = isEnabled => (
  Number(isEnabled) === 0 ? 'status-pill--warning' : 'status-pill--success'
)

const riskClass = level => {
  if (level === '高') return 'status-pill--danger'
  if (level === '中') return 'status-pill--warning'
  if (level === '低') return 'status-pill--info'
  return 'status-pill--success'
}

const invalidatePathVerification = () => {
  isVerified.value = false
}

const handleComponentChange = async () => {
  if (!config.serverIp || !config.component) return

  isVerified.value = false
  pathLoading.value = true
  errorMessage.value = ''
  try {
    const res = await getLogPath(
      config.serverIp,
      config.component,
      config.username,
      config.password,
      config.useSudo,
    )
    if (res && res.path) {
      config.logPath = res.path
      isVerified.value = true
    }
  } catch (error) {
    isVerified.value = false
    errorMessage.value = error?.message || '自动探测日志路径失败'
  } finally {
    pathLoading.value = false
  }
}

const handlePrivilegeToggle = () => {
  isVerified.value = false
  if (config.serverIp && config.component) {
    handleComponentChange()
  }
}

const handleAddConfig = async () => {
  loading.value = true
  errorMessage.value = ''
  try {
    await addConfig({
      serverIp: config.serverIp,
      component: config.component,
      configKey: 'error_log_path',
      configValue: config.logPath,
      isEnabled: 1,
      username: config.username,
      password: config.password,
      useSudo: config.useSudo,
    })

    config.serverIp = ''
    config.component = ''
    config.logPath = ''
    config.username = ''
    config.password = ''
    config.useSudo = false
    isVerified.value = false
    errorMessage.value = ''
    showCreateForm.value = false
    ElMessage.success('项目日志配置已保存')
    await fetchConfigs()
  } catch (error) {
    errorMessage.value = error.message || '添加配置失败，请检查后重试'
  } finally {
    loading.value = false
  }
}

const fetchConfigs = async () => {
  listLoading.value = true
  try {
    const res = await listConfigs()
    if (Array.isArray(res)) {
      monitorList.value = res
    } else if (res && Array.isArray(res.data)) {
      monitorList.value = res.data
    } else {
      monitorList.value = []
    }
  } catch (error) {
    console.error('Failed to list configs', error)
  } finally {
    listLoading.value = false
  }
}

const openLogDrawer = async (row, autoAnalyze = false) => {
  activeRow.value = row
  logKeyword.value = ''
  liveLogContent.value = ''
  aiResult.value = null
  logDrawerVisible.value = true
  await loadLiveLogs()
  if (autoAnalyze) {
    await runAiAnalysis()
  }
}

const loadLiveLogs = async () => {
  if (!activeRow.value) return
  logLoading.value = true
  try {
    const data = await readProjectLogs({
      configId: activeRow.value.id,
      lines: logLines.value,
      keyword: logKeyword.value,
    })
    liveLogContent.value = data?.content || ''
  } catch (error) {
    ElMessage.error(error?.message || '拉取日志失败')
  } finally {
    logLoading.value = false
  }
}

const loadAISources = async () => {
  try {
    const data = await getAISettings()
    aiProviders.value = Array.isArray(data?.providers) ? data.providers : []
    defaultDiagModel.value = data?.current?.model || ''
    const diagP = aiProviders.value.find(p => p.isDiagnosisActive) || aiProviders.value[0]
    if (diagP && !selectedProviderId.value) {
      selectedProviderId.value = diagP.id
    }
  } catch {
    // non-fatal
  }
}

const runAiAnalysis = async () => {
  if (!activeRow.value) return
  aiAnalyzing.value = true
  try {
    const data = await executeDiagnosis({
      configId: activeRow.value.id,
      providerId: selectedProviderId.value || 0,
      lines: logLines.value,
    })
    aiResult.value = data
    if (data?.rawLog && data.rawLog !== '无' && !liveLogContent.value) {
      liveLogContent.value = data.rawLog
    }
    ElMessage.success(`AI 诊断完成（${data?.modelUsed || currentDiagAILabel.value}）`)
  } catch (error) {
    ElMessage.error(error?.message || 'AI 日志分析失败')
  } finally {
    aiAnalyzing.value = false
  }
}

const handleDelete = async id => {
  try {
    await deleteConfig(id)
    ElMessage.success('监控任务已删除')
    await fetchConfigs()
  } catch (error) {
    ElMessage.error(error?.message || '删除监控任务失败')
  }
}

const handleToggleStatus = async row => {
  try {
    const nextEnabled = Number(row?.isEnabled) === 0 ? 1 : 0
    await updateConfigStatus(row.id, nextEnabled)
    ElMessage.success(nextEnabled === 1 ? '监控已恢复' : '监控已暂停')
    await fetchConfigs()
  } catch (error) {
    ElMessage.error(error?.message || '更新监控状态失败')
  }
}

onMounted(() => {
  fetchConfigs()
  loadAISources()
})
</script>

<style scoped>
.diagnosis-page { display: grid; gap: 1.25rem; }
.diagnosis-hero { background: linear-gradient(135deg, #fffdf6 0%, #f1f8ec 100%); }
.diagnosis-hero code { background: #f3eddb; padding: 0.1rem 0.4rem; border-radius: 6px; font-size: 0.85em; }
.hero-actions { display: flex; flex-wrap: wrap; align-items: center; justify-content: flex-end; gap: .75rem; }
.ai-source-pill { text-decoration: none; cursor: pointer; }
.diagnosis-create-card { border-color: rgba(25, 191, 174, .28); }
.step-badge { border-radius: 999px; background: #e4f7f3; color: #158f84; padding: .5rem .85rem; font-size: .75rem; font-weight: 800; }
.form-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: .25rem 1rem; }
.form-grid__wide { grid-column: span 3; }
.path-field { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: .75rem; width: 100%; }
.verified-label { color: #69ad38; font-size: .75rem; font-weight: 800; }
.privilege-row { display: flex; align-items: center; justify-content: space-between; gap: 1rem; width: 100%; padding: .9rem 1rem; }
.privilege-row div { display: grid; gap: .2rem; }
.privilege-row strong { color: var(--color-ui-text); font-size: .875rem; }
.privilege-row span { color: var(--color-ui-subtext); font-size: .75rem; }
.form-actions { display: flex; justify-content: flex-end; gap: .75rem; margin-top: 1rem; padding-top: 1rem; border-top: 1px dashed var(--color-ui-border); }
.diagnosis-table-wrap { overflow-x: auto; border: 1px solid var(--color-ui-border); border-radius: 18px; }
.server-cell { display: flex; align-items: center; gap: .6rem; }
.server-dot { width: .55rem; height: .55rem; border-radius: 50%; background: #69ad38; box-shadow: 0 0 0 4px rgba(105, 173, 56, .12); }
.component-name { color: var(--color-ui-text); }
.path-code { display: inline-block; max-width: 100%; overflow: hidden; text-overflow: ellipsis; color: #725d42; font-family: ui-monospace, SFMono-Regular, Consolas, monospace; font-size: .78rem; white-space: nowrap; }
.table-actions { display: flex; justify-content: flex-end; gap: .35rem; }
.empty-state { display: grid; justify-items: center; gap: .65rem; padding: 3rem 1rem; text-align: center; color: var(--color-ui-subtext); }
.empty-state__icon { display: grid; width: 3.5rem; height: 3.5rem; place-items: center; border-radius: 20px; background: #e4f7f3; color: #19bfae; font-size: 2rem; }
.empty-state h4 { margin: .25rem 0 0; color: var(--color-ui-text); font-size: 1rem; }
.empty-state p { margin: 0 0 .35rem; font-size: .85rem; }
.drawer-head { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: .75rem; width: 100%; }
.drawer-head h3 { margin: 0; font-size: 1.05rem; color: var(--color-ui-text); }
.drawer-head p { margin: .15rem 0 0; font-size: .78rem; color: var(--color-ui-subtext); }
.drawer-actions { display: flex; flex-wrap: wrap; align-items: center; gap: .5rem; }
.drawer-body { display: grid; gap: 1rem; }
.ai-result-card { padding: 1rem 1.15rem; border-radius: 16px; border: 1px solid #d7ece7; background: #f4fbf9; display: grid; gap: .55rem; }
.ai-result-card__head { display: flex; align-items: center; justify-content: space-between; gap: .5rem; }
.ai-summary, .ai-detail { margin: 0; font-size: .88rem; line-height: 1.6; color: var(--color-ui-text); }
.ai-actions { margin: .25rem 0 0; padding-left: 1.25rem; font-size: .84rem; color: #4f3b2b; line-height: 1.65; }
.terminal-log-box { background: #2b2118; color: #f7efe2; border-radius: 14px; padding: 1rem; max-height: 62vh; overflow: auto; font-family: ui-monospace, SFMono-Regular, Consolas, monospace; font-size: .78rem; line-height: 1.55; }
.terminal-log-box pre { margin: 0; white-space: pre-wrap; word-break: break-word; }
.status-pill--danger { background: #fdecec; color: #c43d3d; }
@media (max-width: 900px) {
  .form-grid { grid-template-columns: 1fr 1fr; }
  .form-grid__wide { grid-column: span 2; }
}
@media (max-width: 640px) {
  .hero-actions { justify-content: flex-start; }
  .form-grid { grid-template-columns: 1fr; }
  .form-grid__wide { grid-column: auto; }
  .path-field { grid-template-columns: 1fr; }
  .privilege-row { align-items: flex-start; }
}
</style>
