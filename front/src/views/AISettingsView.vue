<template>
  <div v-loading="loading" class="app-page ai-settings-page">
    <section class="page-hero ai-hero">
      <div>
        <div class="section-eyebrow">AI Model &amp; Providers</div>
        <h2>AI 模型与源设置</h2>
        <p>集中管理 DeepSeek 官方、New API / 中转站、Sable、OpenRouter 等 OpenAI 兼容接口，切换后零重启立即对诊断与灵枢助手生效。</p>
      </div>
      <span class="status-pill" :class="currentState.configured ? 'status-pill--success' : 'status-pill--warning'">
        {{ currentState.configured ? `已接入 · ${currentState.model || '未选模型'}` : '暂未配置可用 AI 源' }}
      </span>
    </section>

    <div class="ai-body-grid">
      <div class="ai-main-column">
        <section class="section-card">
          <div class="section-header">
            <div>
              <div class="section-eyebrow">Saved providers</div>
              <h3>已保存的 AI 源</h3>
              <p>共 {{ providers.length }} 个配置源，点击即可毫秒切换当前生效模型。</p>
            </div>
            <el-button type="primary" plain @click="startCreate">新增 AI 源</el-button>
          </div>

          <div v-if="providers.length" class="provider-list">
            <article
              v-for="item in providers"
              :key="item.id"
              class="provider-card"
              :class="{ 'is-active': item.isActive, 'is-editing': form.id === item.id }"
            >
              <div class="provider-card__head">
                <div class="provider-card__title">
                  <strong>{{ item.name }}</strong>
                  <span v-if="item.isActive" class="status-pill status-pill--success">当前生效</span>
                </div>
                <div class="provider-card__actions">
                  <el-button
                    v-if="!item.isActive"
                    type="primary"
                    size="small"
                    :loading="activatingId === item.id"
                    @click="handleActivate(item)"
                  >
                    切换启用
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
                  <small>默认 / 诊断模型</small>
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
            还没有保存的 AI 源，请在下方选择快捷预设或填写任意 OpenAI 兼容地址。
          </div>
        </section>

        <section ref="editorRef" class="section-card">
          <div class="section-header">
            <div>
              <div class="section-eyebrow">{{ form.id ? 'Edit provider' : 'Add provider' }}</div>
              <h3>{{ form.id ? `编辑 AI 源：${form.name || ''}` : '新增 AI 源配置' }}</h3>
              <p>选择常用快捷预设可自动填充 Base URL 与推荐模型，仅需粘贴 API Key。</p>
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
                <el-input v-model="form.name" clearable placeholder="例如：DeepSeek 官方 / 微光 API" />
              </el-form-item>

              <el-form-item label="API Base URL（OpenAI 兼容地址）">
                <el-input v-model="form.baseUrl" clearable placeholder="https://api.deepseek.com 或 https://xxx/v1" />
              </el-form-item>

              <el-form-item class="ai-form-grid__wide" label="API Key">
                <el-input
                  v-model="form.apiKey"
                  type="password"
                  show-password
                  clearable
                  autocomplete="new-password"
                  :placeholder="form.id && form.hasApiKey ? `已保存密钥 ${form.apiKeyMasked}，留空则保持不变` : 'sk-...'"
                />
              </el-form-item>

              <el-form-item label="默认模型（日志诊断 / 常规对话）">
                <div class="model-field-row">
                  <el-select
                    v-model="form.model"
                    filterable
                    allow-create
                    default-first-option
                    clearable
                    placeholder="选择或直接输入模型名"
                    style="flex: 1"
                  >
                    <el-option v-for="m in modelChoices" :key="m" :label="m" :value="m" />
                  </el-select>
                  <el-button :loading="fetchingModels" @click="handleFetchModels">拉取模型</el-button>
                </div>
              </el-form-item>

              <el-form-item label="灵枢助手模型（可选，留空同默认模型）">
                <el-select
                  v-model="form.agentModel"
                  filterable
                  allow-create
                  default-first-option
                  clearable
                  placeholder="留空则跟随默认模型"
                  style="width: 100%"
                >
                  <el-option v-for="m in modelChoices" :key="m" :label="m" :value="m" />
                </el-select>
              </el-form-item>
            </div>

            <div class="form-actions">
              <el-button type="primary" :loading="saving" @click="handleSave(true)">
                保存并立即启用
              </el-button>
              <el-button :loading="saving" @click="handleSave(false)">
                仅保存配置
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
              <strong>{{ lastTestMessage || '可先点击「测试连通性」确认 Key 与模型可用，再保存切换。' }}</strong>
            </div>
          </div>
        </section>
      </div>

      <aside class="section-card ai-side-panel">
        <div class="section-header">
          <div>
            <div class="section-eyebrow">Active runtime</div>
            <h3>当前生效状态</h3>
            <p>热切换机制说明与安全保障。</p>
          </div>
        </div>

        <div class="saved-contact">
          <span>正在使用的 AI 源</span>
          <strong>{{ activeProvider?.name || (currentState.configured ? '环境变量默认源' : '未配置') }}</strong>
          <small class="mono-line">{{ currentState.baseUrl || '-' }}</small>
          <small class="mono-line">
            诊断：{{ currentState.model || '-' }} · 助手：{{ currentState.agentModel || currentState.model || '-' }}
          </small>
        </div>

        <div class="rule-list">
          <div class="rule-item">
            <span>01</span>
            <div>
              <strong>密钥加密存储</strong>
              <p>所有 API Key 均经 AES-256-GCM 加密后存于本地 SQLite，界面仅展示脱敏前后缀，编辑其他项时留空自动保留原密钥。</p>
            </div>
          </div>
          <div class="rule-item">
            <span>02</span>
            <div>
              <strong>全链路热生效</strong>
              <p>切换后无需重启服务，立即同步到「定时日志巡检」「手动 AI 分析」「灵枢原生助手」以及「按需 OpenCode 引擎」。</p>
            </div>
          </div>
          <div class="rule-item">
            <span>03</span>
            <div>
              <strong>兼容任意中转站</strong>
              <p>标准 OpenAI `/v1/chat/completions` 接口均可直接接入，支持分开指定「轻量诊断模型」和「高阶助手模型」以节省 Token。</p>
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
  { key: 'deepseek', name: 'DeepSeek 官方', baseUrl: 'https://api.deepseek.com', model: 'deepseek-flash', agentModel: 'deepseek-flash' },
  { key: 'lumeos', name: '微光 API', baseUrl: 'https://api.lumeosapi.com/v1', model: 'deepseek-chat', agentModel: '' },
  { key: 'sable', name: 'Sable API', baseUrl: 'https://sableapi.com/v1', model: 'deepseek-v4.1-flash', agentModel: '' },
  { key: 'openrouter', name: 'OpenRouter', baseUrl: 'https://openrouter.ai/api/v1', model: 'deepseek/deepseek-chat', agentModel: '' },
  { key: 'siliconflow', name: '硅基流动', baseUrl: 'https://api.siliconflow.cn/v1', model: 'deepseek-ai/DeepSeek-V3', agentModel: '' },
  { key: 'openai', name: 'OpenAI 兼容', baseUrl: 'https://api.openai.com/v1', model: 'gpt-4o-mini', agentModel: '' },
]

const defaultSuggestedModels = [
  'deepseek-flash',
  'deepseek-chat',
  'deepseek-reasoner',
  'gpt-4o-mini',
  'gpt-4.1-mini',
  'claude-sonnet-4',
]

const editorRef = ref(null)
const loading = ref(false)
const saving = ref(false)
const fetchingModels = ref(false)
const testingForm = ref(false)
const testingId = ref(0)
const activatingId = ref(0)
const deletingId = ref(0)

const providers = ref([])
const remoteModels = ref([])
const lastTestMessage = ref('')
const testStatusTone = ref('')

const currentState = reactive({
  configured: false,
  baseUrl: '',
  model: '',
  agentModel: '',
})

const form = reactive({
  id: 0,
  name: '',
  baseUrl: '',
  apiKey: '',
  apiKeyMasked: '',
  hasApiKey: false,
  model: '',
  agentModel: '',
})

const activeProvider = computed(() => providers.value.find(p => p.isActive) || null)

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
    baseUrl: '',
    apiKey: '',
    apiKeyMasked: '',
    hasApiKey: false,
    model: '',
    agentModel: '',
  })
  remoteModels.value = []
}

function startCreate() {
  resetForm()
  editorRef.value?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
}

function startEdit(item) {
  Object.assign(form, {
    id: item.id,
    name: item.name || '',
    baseUrl: item.baseUrl || '',
    apiKey: '',
    apiKeyMasked: item.apiKeyMasked || '',
    hasApiKey: Boolean(item.hasApiKey),
    model: item.model || '',
    agentModel: item.agentModel || '',
  })
  remoteModels.value = []
  editorRef.value?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
}

function applyPreset(preset) {
  if (!form.id) {
    form.name = preset.name
  } else if (!form.name) {
    form.name = preset.name
  }
  form.baseUrl = preset.baseUrl
  form.model = preset.model
  form.agentModel = preset.agentModel
}

async function loadSettings() {
  loading.value = true
  try {
    const data = await getAISettings()
    providers.value = Array.isArray(data?.providers) ? data.providers : []
    currentState.configured = Boolean(data?.current?.configured)
    currentState.baseUrl = data?.current?.baseUrl || ''
    currentState.model = data?.current?.model || ''
    currentState.agentModel = data?.current?.agentModel || ''
  } catch (error) {
    ElMessage.error(error?.message || '读取 AI 模型设置失败')
  } finally {
    loading.value = false
  }
}

async function handleSave(activate) {
  if (!form.name.trim() || !form.baseUrl.trim() || !form.model.trim()) {
    ElMessage.warning('请填写源名称、API Base URL 和默认模型')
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
      baseUrl: form.baseUrl.trim(),
      apiKey: form.apiKey.trim(),
      model: form.model.trim(),
      agentModel: form.agentModel.trim(),
      activate: Boolean(activate),
    })
    ElMessage.success(activate ? 'AI 源已保存并立即生效' : 'AI 源配置已保存')
    resetForm()
    await loadSettings()
  } catch (error) {
    ElMessage.error(error?.message || '保存失败')
  } finally {
    saving.value = false
  }
}

async function handleActivate(item) {
  activatingId.value = item.id
  try {
    await activateAIProvider(item.id)
    ElMessage.success(`已切换为：${item.name}（${item.model}）`)
    await loadSettings()
  } catch (error) {
    ElMessage.error(error?.message || '切换失败')
  } finally {
    activatingId.value = 0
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
      baseUrl: form.baseUrl.trim(),
      apiKey: form.apiKey.trim(),
    })
    const list = Array.isArray(data?.models) ? data.models : []
    remoteModels.value = list
    ElMessage.success(`成功拉取 ${list.length} 个可用模型`)
  } catch (error) {
    ElMessage.error(error?.message || '拉取模型列表失败')
  } finally {
    fetchingModels.value = false
  }
}

async function handleTestForm() {
  if (!form.baseUrl.trim() || !form.model.trim()) {
    ElMessage.warning('请填写 Base URL 和默认模型后再测试')
    return
  }
  testingForm.value = true
  try {
    const res = await testAIProvider({
      providerId: form.id || 0,
      baseUrl: form.baseUrl.trim(),
      apiKey: form.apiKey.trim(),
      model: form.model.trim(),
    })
    testStatusTone.value = 'is-ok'
    lastTestMessage.value = `测试成功（${res?.model || form.model}，耗时 ${res?.latencyMs ?? '-'} ms，回复：${res?.reply || 'OK'}）`
    ElMessage.success(lastTestMessage.value)
  } catch (error) {
    testStatusTone.value = 'is-err'
    lastTestMessage.value = `测试失败：${error?.message || '请检查地址、密钥或模型名'}`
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
    lastTestMessage.value = `[${item.name}] 连通正常（${res?.model || item.model}，耗时 ${res?.latencyMs ?? '-'} ms，回复：${res?.reply || 'OK'}）`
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

.ai-body-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.35fr) minmax(19rem, 0.65fr);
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
  background: linear-gradient(135deg, #fffef9 0%, #f0faf7 100%);
  box-shadow: 0 0 0 3px rgba(25, 191, 174, 0.11);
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
  align-items: center;
  gap: 0.55rem;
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
  gap: 0.5rem;
  margin-bottom: 1rem;
}

.preset-chip {
  appearance: none;
  padding: 0.38rem 0.78rem;
  border: 1px solid var(--color-ui-border, #dfd3ba);
  border-radius: 999px;
  background: #f7f2e5;
  color: var(--color-ui-text, #4f3b2b);
  font-size: 0.76rem;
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

.model-field-row {
  display: flex;
  width: 100%;
  gap: 0.5rem;
}

.form-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.65rem;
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

.saved-contact {
  display: grid;
  gap: 0.28rem;
  margin-bottom: 1rem;
  padding: 0.95rem 1rem;
  border-radius: 16px;
  background: #f3eddb;
}

.saved-contact span {
  color: var(--color-ui-subtext);
  font-size: 0.72rem;
}

.saved-contact strong {
  color: var(--color-ui-text);
  font-size: 0.92rem;
  font-weight: 800;
}

.mono-line {
  color: #725d42;
  font-family: ui-monospace, SFMono-Regular, Consolas, "Liberation Mono", monospace;
  font-size: 0.74rem;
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
  .ai-body-grid {
    grid-template-columns: 1fr;
  }

  .ai-form-grid,
  .provider-card__meta {
    grid-template-columns: 1fr;
  }
}
</style>
