<template>
  <div v-loading="loading" class="app-page ai-settings-page">
    <section class="page-hero ai-hero">
      <div>
        <div class="section-eyebrow">AI Model &amp; Providers</div>
        <h2>AI 模型与源设置</h2>
        <p>参考 Chatbox 接入体验：支持 OpenAI 兼容、Anthropic (Claude)、Google Gemini 三种协议，一键拉取 <code>/v1/models</code> 搜索点选，并可把「日志诊断 AI」和「灵枢助手 AI」分别绑定到不同服务商。</p>
      </div>
      <span class="status-pill" :class="currentState.diagnosisReady ? 'status-pill--success' : 'status-pill--warning'">
        {{ currentState.diagnosisReady ? `日志 AI 就绪 · ${currentState.model || '-'}` : '暂未配置日志诊断 AI' }}
      </span>
    </section>

    <section class="role-assignment-grid" aria-label="当前角色 AI 分配">
      <article class="role-slot-card role-slot-card--diag">
        <div class="role-slot-card__head">
          <span class="role-badge role-badge--diag">日志诊断专用 AI</span>
          <span class="proto-tag">{{ protocolLabel(currentState.apiType) }}</span>
        </div>
        <strong>{{ diagnosisProvider?.name || (currentState.diagnosisReady ? '环境变量默认源' : '未配置') }}</strong>
        <p class="role-slot-card__model">模型：<code>{{ currentState.model || '未选择' }}</code></p>
        <p class="role-slot-card__url">{{ currentState.baseUrl || '-' }}</p>
        <small>负责：后台定时日志巡检、日志抽屉一键 AI 分析、外部 MCP 诊断工具</small>
      </article>

      <article class="role-slot-card role-slot-card--agent">
        <div class="role-slot-card__head">
          <span class="role-badge role-badge--agent">灵枢助手 / OpenCode AI</span>
          <span class="proto-tag">{{ protocolLabel(currentState.agentApiType) }}</span>
        </div>
        <strong>{{ agentProvider?.name || (currentState.configured ? '环境变量默认源' : '未配置') }}</strong>
        <p class="role-slot-card__model">模型：<code>{{ currentState.agentModel || currentState.model || '未选择' }}</code></p>
        <p class="role-slot-card__url">{{ currentState.agentBaseUrl || currentState.baseUrl || '-' }}</p>
        <small>负责：灵枢运维助手多轮排查、意图识别与按需 OpenCode 引擎</small>
      </article>
    </section>

    <div class="ai-body-grid">
      <div class="ai-main-column">
        <section class="section-card">
          <div class="section-header">
            <div>
              <div class="section-eyebrow">Saved providers</div>
              <h3>已保存的 AI 服务商</h3>
              <p>共 {{ providers.length }} 个源，可单独切换为「日志诊断 AI」或「灵枢助手 AI」，无需重启立即生效。</p>
            </div>
            <el-button type="primary" plain @click="startCreate">+ 新增 AI 源</el-button>
          </div>

          <div v-if="providers.length" class="provider-list">
            <article
              v-for="item in providers"
              :key="item.id"
              class="provider-card"
              :class="{ 'is-active': item.isDiagnosisActive || item.isAgentActive, 'is-editing': form.id === item.id }"
            >
              <div class="provider-card__head">
                <div class="provider-card__title">
                  <strong>{{ item.name }}</strong>
                  <span class="proto-tag">{{ protocolLabel(item.apiType) }}</span>
                  <span v-if="item.isDiagnosisActive" class="status-pill status-pill--success">日志诊断</span>
                  <span v-if="item.isAgentActive" class="status-pill status-pill--info">灵枢助手</span>
                </div>
                <div class="provider-card__actions">
                  <el-button
                    v-if="!item.isDiagnosisActive"
                    type="primary"
                    size="small"
                    :loading="activatingKey === `${item.id}:diagnosis`"
                    @click="handleActivate(item, 'diagnosis')"
                  >
                    设为日志 AI
                  </el-button>
                  <el-button
                    v-if="!item.isAgentActive"
                    size="small"
                    plain
                    type="success"
                    :loading="activatingKey === `${item.id}:agent`"
                    @click="handleActivate(item, 'agent')"
                  >
                    设为助手 AI
                  </el-button>
                  <el-button
                    v-if="!(item.isDiagnosisActive && item.isAgentActive)"
                    size="small"
                    :loading="activatingKey === `${item.id}:all`"
                    @click="handleActivate(item, 'all')"
                  >
                    全部用此源
                  </el-button>
                  <el-button size="small" :loading="testingId === item.id" @click="handleQuickTest(item)">
                    测试
                  </el-button>
                  <el-button size="small" @click="startEdit(item)">编辑</el-button>
                  <el-popconfirm
                    :title="`确定删除 AI 源「${item.name}」吗？`"
                    confirm-button-text="删除"
                    cancel-button-text="取消"
                    @confirm="handleDelete(item)"
                  >
                    <template #reference>
                      <el-button size="small" type="danger" plain :loading="deletingId === item.id">删除</el-button>
                    </template>
                  </el-popconfirm>
                </div>
              </div>

              <div class="provider-card__meta">
                <span>
                  <small>接口地址</small>
                  <code>{{ item.baseUrl }}</code>
                </span>
                <span>
                  <small>日志诊断模型</small>
                  <code>{{ item.model }}</code>
                </span>
                <span>
                  <small>助手模型</small>
                  <code>{{ item.agentModel || item.model }}</code>
                </span>
                <span>
                  <small>API Key</small>
                  <code>{{ item.hasApiKey ? item.apiKeyMasked : '未填写' }}</code>
                </span>
              </div>
            </article>
          </div>

          <div v-else class="empty-provider-tip soft-panel">
            还没有保存的 AI 源，请在下方选择快捷预设或填写任意 API 地址。
          </div>
        </section>

        <section ref="editorRef" class="section-card">
          <div class="section-header">
            <div>
              <div class="section-eyebrow">{{ form.id ? 'Edit provider' : 'Add provider' }}</div>
              <h3>{{ form.id ? `编辑 AI 源：${form.name || ''}` : '新增 AI 源配置' }}</h3>
              <p>点选预设自动填充地址与协议；填好 Key 后点击「从接口获取模型」即可直接搜索点选，不用手敲模型名。</p>
            </div>
            <el-button v-if="form.id" link @click="startCreate">切回新增</el-button>
          </div>

          <div class="preset-strip" aria-label="快捷预设">
            <button
              v-for="preset in presets"
              :key="preset.key"
              type="button"
              class="preset-chip"
              @click="applyPreset(preset)"
            >
              <span>{{ preset.name }}</span>
            </button>
          </div>

          <el-form label-position="top" @submit.prevent>
            <div class="ai-form-grid">
              <el-form-item label="源名称">
                <el-input v-model="form.name" clearable placeholder="例如：微光 API / DeepSeek 官方 / Gemini" />
              </el-form-item>

              <el-form-item label="API 协议格式">
                <el-radio-group v-model="form.apiType" class="proto-radio">
                  <el-radio-button value="openai">OpenAI 兼容</el-radio-button>
                  <el-radio-button value="anthropic">Claude 原生</el-radio-button>
                  <el-radio-button value="gemini">Gemini 原生</el-radio-button>
                </el-radio-group>
              </el-form-item>

              <el-form-item class="ai-form-grid__wide" label="API Base URL（域名即可，自动补全 /v1；末尾加 # 可强制原样路径）">
                <el-input
                  v-model="form.baseUrl"
                  clearable
                  placeholder="例如：https://api.lumeosapi.com/v1 或 https://api.deepseek.com"
                />
                <div class="url-preview">
                  <span>实际请求地址：</span>
                  <code>{{ previewRequestUrl }}</code>
                </div>
              </el-form-item>

              <el-form-item class="ai-form-grid__wide" label="API Key">
                <div class="key-fetch-row">
                  <el-input
                    v-model="form.apiKey"
                    type="password"
                    show-password
                    clearable
                    autocomplete="new-password"
                    style="flex: 1"
                    :placeholder="form.id && form.hasApiKey ? `已加密保存 ${form.apiKeyMasked}，留空保持不变` : '粘贴 API Key（sk-... / AIza...）'"
                  />
                  <el-button type="primary" plain :loading="fetchingModels" @click="handleFetchModels">
                    从接口获取模型 (/models)
                  </el-button>
                </div>
              </el-form-item>

              <div v-if="remoteModels.length" class="model-picker-panel ai-form-grid__wide">
                <div class="model-picker-panel__head">
                  <div>
                    <strong>已从接口拉取 {{ remoteModels.length }} 个可用模型</strong>
                    <small>点模型名设为「日志诊断模型」，点右侧「+助手」设为「灵枢助手模型」</small>
                  </div>
                  <el-input
                    v-model="modelSearch"
                    size="small"
                    clearable
                    placeholder="搜索模型（如 flash / deepseek / claude / gemini）"
                    style="width: 260px"
                  />
                </div>
                <div class="model-picker-list custom-scrollbar">
                  <div
                    v-for="m in filteredRemoteModels"
                    :key="m"
                    class="model-chip-row"
                    :class="{ 'is-diag-picked': form.model === m, 'is-agent-picked': form.agentModel === m }"
                  >
                    <button type="button" class="model-chip-main" @click="pickDiagnosisModel(m)">
                      <span v-if="form.model === m" class="picked-check">✓</span>
                      <code>{{ m }}</code>
                    </button>
                    <button
                      type="button"
                      class="model-chip-sub"
                      :class="{ 'is-selected': form.agentModel === m }"
                      @click="pickAgentModel(m)"
                    >
                      {{ form.agentModel === m ? '助手 ✓' : '+助手' }}
                    </button>
                  </div>
                  <div v-if="!filteredRemoteModels.length" class="model-picker-empty">
                    没有匹配「{{ modelSearch }}」的模型
                  </div>
                </div>
                <div v-if="filteredRemoteModelsTotal > modelDisplayLimit" class="model-picker-more">
                  当前显示前 {{ modelDisplayLimit }} / {{ filteredRemoteModelsTotal }} 个匹配模型，可输入关键词筛选或
                  <el-button link type="primary" size="small" @click="modelDisplayLimit += 100">展开更多</el-button>
                </div>
              </div>

              <el-form-item label="日志诊断模型（必选，可搜索下拉或手输）">
                <el-select
                  v-model="form.model"
                  filterable
                  allow-create
                  default-first-option
                  clearable
                  placeholder="点上方「获取模型」选择，或直接输入模型名"
                  style="width: 100%"
                >
                  <el-option v-for="m in modelChoices" :key="m" :label="m" :value="m" />
                </el-select>
              </el-form-item>

              <el-form-item label="灵枢助手模型（可选，留空同日志诊断模型）">
                <el-select
                  v-model="form.agentModel"
                  filterable
                  allow-create
                  default-first-option
                  clearable
                  placeholder="留空则跟随日志诊断模型"
                  style="width: 100%"
                >
                  <el-option v-for="m in modelChoices" :key="m" :label="m" :value="m" />
                </el-select>
              </el-form-item>
            </div>

            <div class="form-actions">
              <el-button type="primary" :loading="saving" @click="handleSave('diagnosis')">
                保存并设为日志 AI
              </el-button>
              <el-button type="success" plain :loading="saving" @click="handleSave('all')">
                保存并全局启用
              </el-button>
              <el-button :loading="saving" @click="handleSave('none')">
                仅保存
              </el-button>
              <el-button :loading="testingForm" @click="handleTestForm">
                测试连通性
              </el-button>
            </div>
          </el-form>

          <div class="delivery-preview soft-panel">
            <div class="delivery-icon" :class="testStatusTone">✦</div>
            <div>
              <span>最近一次连通性测试</span>
              <strong>{{ lastTestMessage || '建议先点击「从接口获取模型」选好模型，再点「测试连通性」验证通过。' }}</strong>
            </div>
          </div>
        </section>
      </div>

      <aside class="section-card ai-side-panel">
        <div class="section-header">
          <div>
            <div class="section-eyebrow">Compatibility &amp; tips</div>
            <h3>Chatbox 同款兼容能力</h3>
            <p>适配各类官方源与中转站。</p>
          </div>
        </div>

        <div class="rule-list">
          <div class="rule-item">
            <span>01</span>
            <div>
              <strong>日志与助手独立切源</strong>
              <p>日志巡检可以单独绑到便宜/免费模型（如 Flash / 中转站），灵枢助手继续用强模型，互不干扰。</p>
            </div>
          </div>
          <div class="rule-item">
            <span>02</span>
            <div>
              <strong>一键拉取 `/v1/models`</strong>
              <p>兼容 OpenAI <code>/v1/models</code>、Claude <code>/v1/models</code>、Gemini <code>/v1beta/models</code>，搜索点选免手打。</p>
            </div>
          </div>
          <div class="rule-item">
            <span>03</span>
            <div>
              <strong>中转站 JSON 容错</strong>
              <p>若中转站不支持 <code>json_object</code> 返回 400，日志诊断引擎会自动去掉该参数重试并提取结构化结果。</p>
            </div>
          </div>
          <div class="rule-item">
            <span>04</span>
            <div>
              <strong>密钥加密与防踩坑</strong>
              <p>所有 API Key 经 AES-256-GCM 加密存库；Base URL 自动补全 <code>/v1</code>（末尾加 <code>#</code> 可原样直连）。</p>
            </div>
          </div>
        </div>
      </aside>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import {
  activateAIProvider,
  deleteAIProvider,
  fetchAIModels,
  getAISettings,
  saveAIProvider,
  testAIProvider,
} from '../api/aiSettings'

const presets = [
  { key: 'deepseek', name: 'DeepSeek 官方', apiType: 'openai', baseUrl: 'https://api.deepseek.com', model: 'deepseek-flash', agentModel: 'deepseek-flash' },
  { key: 'lumeos', name: '微光 API (New API)', apiType: 'openai', baseUrl: 'https://api.lumeosapi.com/v1', model: '', agentModel: '' },
  { key: 'sable', name: 'Sable API', apiType: 'openai', baseUrl: 'https://sableapi.com/v1', model: 'deepseek-v4.1-flash', agentModel: '' },
  { key: 'anthropic', name: 'Claude (Anthropic)', apiType: 'anthropic', baseUrl: 'https://api.anthropic.com', model: 'claude-sonnet-4-20250514', agentModel: '' },
  { key: 'gemini', name: 'Google Gemini', apiType: 'gemini', baseUrl: 'https://generativelanguage.googleapis.com', model: 'gemini-2.5-flash', agentModel: '' },
  { key: 'openrouter', name: 'OpenRouter', apiType: 'openai', baseUrl: 'https://openrouter.ai/api/v1', model: 'deepseek/deepseek-chat', agentModel: '' },
  { key: 'siliconflow', name: '硅基流动', apiType: 'openai', baseUrl: 'https://api.siliconflow.cn/v1', model: 'deepseek-ai/DeepSeek-V3', agentModel: '' },
  { key: 'ollama', name: 'Ollama 本地', apiType: 'openai', baseUrl: 'http://127.0.0.1:11434/v1', model: 'qwen2.5:7b', agentModel: '' },
]

const defaultSuggestedModels = [
  'deepseek-flash',
  'deepseek-chat',
  'deepseek-reasoner',
  'gemini-2.5-flash',
  'gpt-4o-mini',
  'claude-sonnet-4-20250514',
]

const editorRef = ref(null)
const loading = ref(false)
const saving = ref(false)
const fetchingModels = ref(false)
const testingForm = ref(false)
const testingId = ref(0)
const activatingKey = ref('')
const deletingId = ref(0)

const providers = ref([])
const remoteModels = ref([])
const modelSearch = ref('')
const modelDisplayLimit = ref(60)
const lastTestMessage = ref('')
const testStatusTone = ref('')

const currentState = reactive({
  configured: false,
  diagnosisReady: false,
  apiType: 'openai',
  baseUrl: '',
  model: '',
  agentApiType: 'openai',
  agentBaseUrl: '',
  agentModel: '',
})

const form = reactive({
  id: 0,
  name: '',
  apiType: 'openai',
  baseUrl: '',
  apiKey: '',
  apiKeyMasked: '',
  hasApiKey: false,
  model: '',
  agentModel: '',
})

const diagnosisProvider = computed(() => providers.value.find(p => p.isDiagnosisActive) || null)
const agentProvider = computed(() => providers.value.find(p => p.isAgentActive) || null)

function protocolLabel(apiType) {
  const t = String(apiType || 'openai').toLowerCase()
  if (t === 'anthropic') return 'Claude'
  if (t === 'gemini') return 'Gemini'
  return 'OpenAI'
}

const previewRequestUrl = computed(() => {
  const raw = String(form.baseUrl || '').trim()
  if (!raw) return '填写 Base URL 后实时预览最终请求路径'
  if (raw.endsWith('#')) return raw.slice(0, -1)
  const bu = raw.replace(/\/+$/, '')
  if (form.apiType === 'anthropic') {
    if (bu.endsWith('/messages')) return bu
    if (bu.endsWith('/v1')) return `${bu}/messages`
    return `${bu}/v1/messages`
  }
  if (form.apiType === 'gemini') {
    const m = String(form.model || 'gemini-2.5-flash').trim().replace(/^models\//, '')
    if (bu.includes(':generateContent')) return bu
    if (bu.endsWith('/v1beta') || bu.endsWith('/v1')) return `${bu}/models/${m}:generateContent`
    return `${bu}/v1beta/models/${m}:generateContent`
  }
  if (bu.endsWith('/chat/completions')) return bu
  try {
    const u = new URL(bu)
    const cleanPath = (u.pathname || '').replace(/\/+$/, '')
    if (!cleanPath && !u.hostname.toLowerCase().includes('api.deepseek.com')) {
      return `${bu}/v1/chat/completions`
    }
  } catch {
    // partial URL while typing
  }
  return `${bu}/chat/completions`
})

const allFilteredRemoteModels = computed(() => {
  const q = String(modelSearch.value || '').trim().toLowerCase()
  if (!q) return remoteModels.value
  return remoteModels.value.filter(m => m.toLowerCase().includes(q))
})

const filteredRemoteModelsTotal = computed(() => allFilteredRemoteModels.value.length)
const filteredRemoteModels = computed(() => allFilteredRemoteModels.value.slice(0, modelDisplayLimit.value))

const modelChoices = computed(() => {
  const set = new Set([...remoteModels.value, ...defaultSuggestedModels])
  if (form.model) set.add(form.model)
  if (form.agentModel) set.add(form.agentModel)
  return Array.from(set)
})

function resetForm() {
  Object.assign(form, {
    id: 0,
    name: '',
    apiType: 'openai',
    baseUrl: '',
    apiKey: '',
    apiKeyMasked: '',
    hasApiKey: false,
    model: '',
    agentModel: '',
  })
  remoteModels.value = []
  modelSearch.value = ''
  modelDisplayLimit.value = 60
}

function startCreate() {
  resetForm()
  editorRef.value?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
}

function startEdit(item) {
  Object.assign(form, {
    id: item.id,
    name: item.name || '',
    apiType: item.apiType || 'openai',
    baseUrl: item.baseUrl || '',
    apiKey: '',
    apiKeyMasked: item.apiKeyMasked || '',
    hasApiKey: Boolean(item.hasApiKey),
    model: item.model || '',
    agentModel: item.agentModel || '',
  })
  remoteModels.value = []
  modelSearch.value = ''
  modelDisplayLimit.value = 60
  editorRef.value?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
}

function applyPreset(preset) {
  if (!form.id || !form.name) {
    form.name = preset.name
  }
  form.apiType = preset.apiType || 'openai'
  form.baseUrl = preset.baseUrl
  if (preset.model) form.model = preset.model
  form.agentModel = preset.agentModel || ''
}

function pickDiagnosisModel(m) {
  form.model = m
  ElMessage.success(`已选定日志诊断模型：${m}`)
}

function pickAgentModel(m) {
  form.agentModel = form.agentModel === m ? '' : m
  if (form.agentModel) {
    ElMessage.success(`已选定灵枢助手模型：${m}`)
  }
}

async function loadSettings() {
  loading.value = true
  try {
    const data = await getAISettings()
    providers.value = Array.isArray(data?.providers) ? data.providers : []
    currentState.configured = Boolean(data?.current?.configured)
    currentState.diagnosisReady = Boolean(data?.current?.diagnosisReady ?? data?.current?.configured)
    currentState.apiType = data?.current?.apiType || 'openai'
    currentState.baseUrl = data?.current?.baseUrl || ''
    currentState.model = data?.current?.model || ''
    currentState.agentApiType = data?.current?.agentApiType || currentState.apiType
    currentState.agentBaseUrl = data?.current?.agentBaseUrl || currentState.baseUrl
    currentState.agentModel = data?.current?.agentModel || currentState.model
  } catch (error) {
    ElMessage.error(error?.message || '读取 AI 模型设置失败')
  } finally {
    loading.value = false
  }
}

async function handleSave(activateRole) {
  if (!form.name.trim() || !form.baseUrl.trim() || !form.model.trim()) {
    ElMessage.warning('请填写源名称、API Base URL 和日志诊断模型')
    return
  }
  if (!form.id && !form.apiKey.trim()) {
    ElMessage.warning('新增 AI 源时请填写 API Key')
    return
  }
  saving.value = true
  try {
    await saveAIProvider({
      id: form.id || 0,
      name: form.name.trim(),
      apiType: form.apiType || 'openai',
      baseUrl: form.baseUrl.trim(),
      apiKey: form.apiKey.trim(),
      model: form.model.trim(),
      agentModel: form.agentModel.trim(),
      activateRole: activateRole || 'none',
    })
    const msgMap = {
      diagnosis: '已保存并设为「日志诊断 AI」',
      all: '已保存并全局启用',
      none: 'AI 源配置已保存',
    }
    ElMessage.success(msgMap[activateRole] || '已保存')
    resetForm()
    await loadSettings()
  } catch (error) {
    ElMessage.error(error?.message || '保存失败')
  } finally {
    saving.value = false
  }
}

async function handleActivate(item, role) {
  activatingKey.value = `${item.id}:${role}`
  try {
    await activateAIProvider(item.id, role)
    const label = role === 'diagnosis' ? '日志诊断 AI' : (role === 'agent' ? '灵枢助手 AI' : '全局 AI 源')
    ElMessage.success(`已将${label}切换为：${item.name}（${role === 'agent' ? (item.agentModel || item.model) : item.model}）`)
    await loadSettings()
  } catch (error) {
    ElMessage.error(error?.message || '切换失败')
  } finally {
    activatingKey.value = ''
  }
}

async function handleDelete(item) {
  deletingId.value = item.id
  try {
    await deleteAIProvider(item.id)
    if (form.id === item.id) {
      resetForm()
    }
    ElMessage.success(`已删除 AI 源：${item.name}`)
    await loadSettings()
  } catch (error) {
    ElMessage.error(error?.message || '删除失败')
  } finally {
    deletingId.value = 0
  }
}

async function handleFetchModels() {
  if (!form.baseUrl.trim()) {
    ElMessage.warning('请先填写 API Base URL')
    return
  }
  if (!form.apiKey.trim() && !(form.id && form.hasApiKey)) {
    ElMessage.warning('请先填写 API Key')
    return
  }
  fetchingModels.value = true
  try {
    const data = await fetchAIModels({
      providerId: form.id || 0,
      apiType: form.apiType || 'openai',
      baseUrl: form.baseUrl.trim(),
      apiKey: form.apiKey.trim(),
    })
    const list = Array.isArray(data?.models) ? data.models : []
    remoteModels.value = list
    modelSearch.value = ''
    modelDisplayLimit.value = 60
    if (!form.model && list.length > 0) {
      form.model = list[0]
    }
    ElMessage.success(`成功拉取 ${list.length} 个可用模型，可在下方直接搜索点选`)
  } catch (error) {
    ElMessage.error(error?.message || '拉取模型列表失败')
  } finally {
    fetchingModels.value = false
  }
}

async function handleTestForm() {
  if (!form.baseUrl.trim() || !form.model.trim()) {
    ElMessage.warning('请填写 Base URL 和日志诊断模型后再测试')
    return
  }
  testingForm.value = true
  try {
    const res = await testAIProvider({
      providerId: form.id || 0,
      apiType: form.apiType || 'openai',
      baseUrl: form.baseUrl.trim(),
      apiKey: form.apiKey.trim(),
      model: form.model.trim(),
    })
    testStatusTone.value = 'is-ok'
    lastTestMessage.value = `测试成功（${protocolLabel(res?.apiType)} · ${res?.model || form.model}，耗时 ${res?.latencyMs ?? '-'} ms，回复：${res?.reply || 'OK'}）`
    ElMessage.success(lastTestMessage.value)
  } catch (error) {
    testStatusTone.value = 'is-err'
    lastTestMessage.value = `测试失败：${error?.message || '请检查地址、协议、密钥或模型名'}`
    ElMessage.error(lastTestMessage.value)
  } finally {
    testingForm.value = false
  }
}

async function handleQuickTest(item) {
  testingId.value = item.id
  try {
    const res = await testAIProvider({ providerId: item.id })
    testStatusTone.value = 'is-ok'
    lastTestMessage.value = `[${item.name}] 连通正常（${protocolLabel(item.apiType)} · ${res?.model || item.model}，耗时 ${res?.latencyMs ?? '-'} ms，回复：${res?.reply || 'OK'}）`
    ElMessage.success(lastTestMessage.value)
  } catch (error) {
    testStatusTone.value = 'is-err'
    lastTestMessage.value = `[${item.name}] 测试失败：${error?.message || '未知错误'}`
    ElMessage.error(lastTestMessage.value)
  } finally {
    testingId.value = 0
  }
}

onMounted(() => {
  loadSettings()
})
</script>

<style scoped>
.ai-settings-page {
  display: grid;
  gap: 1.25rem;
}

.ai-hero {
  background: linear-gradient(135deg, #fffdf6 0%, #e9f8f4 100%);
}

.role-assignment-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 1rem;
}

.role-slot-card {
  display: grid;
  gap: 0.35rem;
  padding: 1.1rem 1.2rem;
  border: 1px solid var(--color-ui-border, #e2d7be);
  border-radius: 20px;
  background: #fffdf7;
  box-shadow: 0 10px 24px -22px rgba(79, 59, 43, 0.32);
}

.role-slot-card--diag {
  border-color: #b7e8df;
  background: linear-gradient(135deg, #fffef9 0%, #eefaf7 100%);
}

.role-slot-card--agent {
  border-color: #ecdcb6;
  background: linear-gradient(135deg, #fffef9 0%, #fbf5e6 100%);
}

.role-slot-card__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
}

.role-badge {
  display: inline-flex;
  align-items: center;
  padding: 0.25rem 0.65rem;
  border-radius: 999px;
  font-size: 0.72rem;
  font-weight: 800;
}

.role-badge--diag {
  background: #d8f5ee;
  color: #0e7c71;
}

.role-badge--agent {
  background: #faeec9;
  color: #9b6c07;
}

.proto-tag {
  display: inline-flex;
  align-items: center;
  padding: 0.16rem 0.5rem;
  border: 1px solid #dfd3ba;
  border-radius: 999px;
  background: #f5efe1;
  color: #725d42;
  font-size: 0.68rem;
  font-weight: 800;
}

.role-slot-card strong {
  margin-top: 0.15rem;
  color: var(--color-ui-text, #4f3b2b);
  font-size: 1.02rem;
  font-weight: 800;
}

.role-slot-card__model,
.role-slot-card__url {
  margin: 0;
  font-size: 0.78rem;
  color: var(--color-ui-text, #4f3b2b);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.role-slot-card__model code,
.role-slot-card__url {
  font-family: ui-monospace, SFMono-Regular, Consolas, "Liberation Mono", monospace;
}

.role-slot-card__url {
  color: var(--color-ui-subtext, #8f806d);
  font-size: 0.72rem;
}

.role-slot-card small {
  margin-top: 0.2rem;
  color: var(--color-ui-subtext, #8f806d);
  font-size: 0.72rem;
}

.ai-body-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.38fr) minmax(18rem, 0.62fr);
  gap: 1.25rem;
  align-items: start;
}

.ai-main-column {
  display: grid;
  gap: 1.25rem;
  min-width: 0;
}

.ai-side-panel {
  min-width: 0;
}

.provider-list {
  display: grid;
  gap: 0.85rem;
}

.provider-card {
  padding: 1rem 1.1rem;
  border: 1px solid var(--color-ui-border, #e5dac2);
  border-radius: 18px;
  background: #fffdf7;
  transition: border-color 160ms ease, box-shadow 160ms ease;
}

.provider-card.is-active {
  border-color: var(--app-primary, #19bfae);
  background: linear-gradient(135deg, #fffef9 0%, #f1faf7 100%);
  box-shadow: 0 0 0 3px rgba(25, 191, 174, 0.1);
}

.provider-card.is-editing {
  border-color: #e0ad38;
}

.provider-card__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.65rem;
}

.provider-card__title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.45rem;
  min-width: 0;
}

.provider-card__title strong {
  color: var(--color-ui-text, #4f3b2b);
  font-size: 0.95rem;
  font-weight: 800;
}

.provider-card__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.4rem;
}

.provider-card__meta {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.55rem 1rem;
  margin-top: 0.8rem;
  padding-top: 0.75rem;
  border-top: 1px dashed var(--color-ui-border, #e5dac2);
}

.provider-card__meta span {
  display: grid;
  gap: 0.15rem;
  min-width: 0;
}

.provider-card__meta small {
  color: var(--color-ui-subtext, #8f806d);
  font-size: 0.7rem;
}

.provider-card__meta code {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--color-ui-text, #4f3b2b);
  font-family: ui-monospace, SFMono-Regular, Consolas, "Liberation Mono", monospace;
  font-size: 0.78rem;
}

.empty-provider-tip {
  padding: 1rem;
  color: var(--color-ui-subtext, #8f806d);
  font-size: 0.84rem;
}

.preset-strip {
  display: flex;
  flex-wrap: wrap;
  gap: 0.45rem;
  margin-bottom: 1rem;
}

.preset-chip {
  appearance: none;
  padding: 0.36rem 0.75rem;
  border: 1px solid var(--color-ui-border, #dfd3ba);
  border-radius: 999px;
  background: #f7f2e5;
  color: var(--color-ui-text, #4f3b2b);
  font-size: 0.75rem;
  font-weight: 700;
  cursor: pointer;
  transition: all 150ms ease;
}

.preset-chip:hover {
  border-color: var(--app-primary, #19bfae);
  background: #e3f7f3;
  color: var(--app-primary-active, #109b8f);
}

.ai-form-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 1rem;
}

.ai-form-grid__wide {
  grid-column: 1 / -1;
}

.url-preview {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.3rem;
  margin-top: 0.35rem;
  color: var(--color-ui-subtext, #8f806d);
  font-size: 0.73rem;
}

.url-preview code {
  color: #108479;
  font-family: ui-monospace, SFMono-Regular, Consolas, "Liberation Mono", monospace;
  word-break: break-all;
}

.key-fetch-row {
  display: flex;
  width: 100%;
  gap: 0.55rem;
}

.model-picker-panel {
  margin-bottom: 1rem;
  padding: 0.9rem 1rem;
  border: 1px solid #ccebe5;
  border-radius: 16px;
  background: #f6fcfb;
}

.model-picker-panel__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.6rem;
  margin-bottom: 0.7rem;
}

.model-picker-panel__head strong {
  display: block;
  color: var(--color-ui-text, #4f3b2b);
  font-size: 0.84rem;
}

.model-picker-panel__head small {
  color: var(--color-ui-subtext, #8f806d);
  font-size: 0.71rem;
}

.model-picker-list {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(230px, 1fr));
  gap: 0.45rem;
  max-height: 220px;
  overflow-y: auto;
  padding-right: 0.25rem;
}

.model-chip-row {
  display: flex;
  align-items: center;
  gap: 0.25rem;
  padding: 0.28rem 0.4rem 0.28rem 0.55rem;
  border: 1px solid #dfd3ba;
  border-radius: 11px;
  background: #fffdf7;
  transition: border-color 140ms ease, background-color 140ms ease;
}

.model-chip-row.is-diag-picked {
  border-color: var(--app-primary, #19bfae);
  background: #e5f8f4;
}

.model-chip-main {
  display: flex;
  flex: 1;
  min-width: 0;
  align-items: center;
  gap: 0.3rem;
  padding: 0.15rem 0;
  border: 0;
  background: transparent;
  color: var(--color-ui-text, #4f3b2b);
  text-align: left;
  cursor: pointer;
}

.model-chip-main code {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: ui-monospace, SFMono-Regular, Consolas, "Liberation Mono", monospace;
  font-size: 0.74rem;
}

.picked-check {
  color: #0e8d80;
  font-weight: 900;
}

.model-chip-sub {
  flex: 0 0 auto;
  padding: 0.15rem 0.42rem;
  border: 1px solid #dfd3ba;
  border-radius: 7px;
  background: #f5efe1;
  color: #725d42;
  font-size: 0.66rem;
  font-weight: 700;
  cursor: pointer;
}

.model-chip-sub.is-selected {
  border-color: #d9a938;
  background: #fef3d4;
  color: #9b6c07;
}

.model-picker-empty,
.model-picker-more {
  margin-top: 0.55rem;
  color: var(--color-ui-subtext, #8f806d);
  font-size: 0.73rem;
}

.form-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.6rem;
  margin-top: 0.25rem;
}

.delivery-preview {
  display: flex;
  align-items: center;
  gap: 0.9rem;
  margin-top: 1rem;
  padding: 0.95rem 1rem;
}

.delivery-icon {
  display: grid;
  width: 2.75rem;
  height: 2.75rem;
  flex: 0 0 auto;
  place-items: center;
  border-radius: 15px;
  background: #e4f7f3;
  color: #158f84;
  font-size: 1.15rem;
  font-weight: 900;
}

.delivery-icon.is-err {
  background: #fbeaea;
  color: #c94646;
}

.delivery-preview > div:last-child {
  display: grid;
  gap: 0.18rem;
  min-width: 0;
}

.delivery-preview span {
  color: var(--color-ui-subtext);
  font-size: 0.72rem;
}

.delivery-preview strong {
  color: var(--color-ui-text);
  font-size: 0.84rem;
  overflow-wrap: anywhere;
}

.rule-list {
  display: grid;
  gap: 0.75rem;
}

.rule-item {
  display: grid;
  grid-template-columns: auto 1fr;
  gap: 0.8rem;
  padding: 0.9rem;
  border: 1px solid var(--color-ui-border);
  border-radius: 17px;
  background: #fffdf7;
}

.rule-item > span {
  display: grid;
  width: 2.25rem;
  height: 2.25rem;
  place-items: center;
  border-radius: 13px;
  background: #fff4d6;
  color: #ad7c08;
  font-size: 0.72rem;
  font-weight: 900;
}

.rule-item strong {
  color: var(--color-ui-text);
  font-size: 0.86rem;
}

.rule-item p {
  margin: 0.2rem 0 0;
  color: var(--color-ui-subtext);
  font-size: 0.75rem;
  line-height: 1.55;
}

@media (max-width: 960px) {
  .role-assignment-grid,
  .ai-body-grid {
    grid-template-columns: 1fr;
  }

  .ai-form-grid,
  .provider-card__meta {
    grid-template-columns: 1fr;
  }

  .key-fetch-row {
    flex-direction: column;
  }
}
</style>
