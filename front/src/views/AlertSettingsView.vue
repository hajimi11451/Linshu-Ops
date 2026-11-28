<template>
  <div v-loading="loadingContact" class="app-page notification-page">
    <section class="page-hero notification-hero">
      <div>
        <div class="section-eyebrow">Notification channels</div>
        <h2>通知设置</h2>
        <p>支持 QQ（OneBot / SnowLuma）、SMTP 邮件与 Webhook 多通道高危告警推送。</p>
      </div>
      <span class="status-pill" :class="hasAnyChannel ? 'status-pill--success' : 'status-pill--warning'">
        {{ hasAnyChannel ? '已配置告警通道' : '暂未配置接收通道' }}
      </span>
    </section>

    <div class="notification-body-grid">
      <section class="section-card notification-form-panel">
        <div class="section-header">
          <div>
            <div class="section-eyebrow">Recipients</div>
            <h3>告警接收配置</h3>
            <p>高风险事件会自动并发投递到所有已填写且后端就绪的通道。</p>
          </div>
          <span class="account-chip">{{ username || '未登录' }}</span>
        </div>

        <el-form ref="formRef" :model="form" :rules="rules" label-position="top" @submit.prevent>
          <el-form-item label="QQ 号（通过 HomeNAS SnowLuma / OneBot 推送）" prop="qqTarget">
            <el-input v-model="form.qqTarget" clearable placeholder="例如：1251739657" />
            <div class="field-help">
              后端 OneBot 状态：<strong>{{ channelState.oneBotConfigured ? '已接入' : '未配置 ONEBOT_API_URL' }}</strong>
            </div>
          </el-form-item>

          <el-form-item label="通知邮箱（SMTP）" prop="email">
            <el-input v-model="form.email" clearable placeholder="例如：ops-team@qq.com">
              <template #prefix>
                <el-icon><Message /></el-icon>
              </template>
            </el-input>
            <div class="field-help">
              后端 SMTP 状态：<strong>{{ channelState.mailConfigured ? '已接入' : '未配置 MAIL_USERNAME / MAIL_PASSWORD' }}</strong>
            </div>
          </el-form-item>

          <el-form-item label="自定义 Webhook（可选，支持 Bark / ntfy / 飞书 / 钉钉等）" prop="webhookUrl">
            <el-input v-model="form.webhookUrl" clearable placeholder="https://..." />
          </el-form-item>

          <el-form-item>
            <div class="form-actions">
              <el-button type="primary" :loading="saving" @click="handleSave">
                <el-icon class="mr-1"><Check /></el-icon>
                保存全部设置
              </el-button>
              <el-button :loading="testingChannel === 'qq'" :disabled="!form.qqTarget" @click="handleTest('qq')">
                测试 QQ 推送
              </el-button>
              <el-button :loading="testingChannel === 'email'" :disabled="!form.email" @click="handleTest('email')">
                测试邮件
              </el-button>
              <el-button :loading="testingChannel === 'webhook'" :disabled="!form.webhookUrl" @click="handleTest('webhook')">
                测试 Webhook
              </el-button>
            </div>
          </el-form-item>
        </el-form>

        <div class="delivery-preview soft-panel">
          <div class="delivery-icon">🔔</div>
          <div>
            <span>最近一次测试状态</span>
            <strong>{{ lastTestMessage || '保存配置后可点击上方按钮分别测试各通知通道。' }}</strong>
          </div>
        </div>
      </section>

      <section class="section-card notification-rules-panel">
        <div class="section-header">
          <div>
            <div class="section-eyebrow">Delivery policy</div>
            <h3>推送策略</h3>
            <p>轻量防骚扰设计，只推送高风险事件。</p>
          </div>
        </div>
        <div class="rule-list">
          <div class="rule-item"><span>01</span><div><strong>高危触发</strong><p>仅当服务器离线或 DeepSeek 4.1 判定日志为「高风险」时自动推送。</p></div></div>
          <div class="rule-item"><span>02</span><div><strong>冷却防刷屏</strong><p>同一服务器的同一组件默认 30 分钟冷却期，避免反复告警轰炸。</p></div></div>
          <div class="rule-item"><span>03</span><div><strong>哈希省 Token</strong><p>定时日志扫描若未发现新增日志变化，自动跳过 AI 调用与重复告警。</p></div></div>
        </div>
        <div class="saved-contact">
          <span>已保存接收目标</span>
          <strong>QQ: {{ saved.qqTarget || '未设置' }} · 邮箱: {{ saved.email || '未设置' }}</strong>
        </div>
      </section>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { getAlertContact, saveAlertContact, sendAlertTestMail } from '../api/alert'

const formRef = ref(null)
const loadingContact = ref(false)
const saving = ref(false)
const testingChannel = ref('')
const lastTestMessage = ref('')

const saved = reactive({
  email: '',
  qqTarget: '',
  webhookUrl: '',
})

const channelState = reactive({
  mailConfigured: false,
  oneBotConfigured: false,
})

const form = reactive({
  email: '',
  qqTarget: '',
  webhookUrl: '',
})

const rules = {
  email: [
    {
      validator: (_rule, value, callback) => {
        const text = String(value || '').trim()
        if (!text) return callback()
        if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(text)) {
          return callback(new Error('请输入有效的邮箱地址'))
        }
        callback()
      },
      trigger: ['blur', 'change'],
    },
  ],
}

const username = computed(() => {
  try {
    const raw = localStorage.getItem('user')
    return raw ? (JSON.parse(raw)?.username || '') : ''
  } catch {
    return ''
  }
})

const hasAnyChannel = computed(() => Boolean(saved.email || saved.qqTarget || saved.webhookUrl))

async function loadContact() {
  loadingContact.value = true
  try {
    const data = await getAlertContact(username.value)
    saved.email = String(data?.email || '').trim()
    saved.qqTarget = String(data?.qqTarget || '').trim()
    saved.webhookUrl = String(data?.webhookUrl || '').trim()
    channelState.mailConfigured = Boolean(data?.mailConfigured)
    channelState.oneBotConfigured = Boolean(data?.oneBotConfigured)
    form.email = saved.email
    form.qqTarget = saved.qqTarget
    form.webhookUrl = saved.webhookUrl
  } catch (error) {
    ElMessage.error(error?.message || '读取通知设置失败')
  } finally {
    loadingContact.value = false
  }
}

async function handleSave() {
  if (form.email && formRef.value) {
    try {
      await formRef.value.validateField('email')
    } catch {
      return
    }
  }
  saving.value = true
  try {
    const data = await saveAlertContact({
      email: form.email.trim(),
      qqTarget: form.qqTarget.trim(),
      webhookUrl: form.webhookUrl.trim(),
    })
    saved.email = String(data?.email || '').trim()
    saved.qqTarget = String(data?.qqTarget || '').trim()
    saved.webhookUrl = String(data?.webhookUrl || '').trim()
    ElMessage.success('告警通知设置已保存')
  } catch (error) {
    ElMessage.error(error?.message || '保存失败')
  } finally {
    saving.value = false
  }
}

async function handleTest(channel) {
  testingChannel.value = channel
  try {
    await sendAlertTestMail({
      channel,
      email: form.email.trim(),
      qqTarget: form.qqTarget.trim(),
      webhookUrl: form.webhookUrl.trim(),
    })
    const labelMap = { qq: 'QQ 推送', email: '邮件', webhook: 'Webhook' }
    lastTestMessage.value = `${labelMap[channel]}测试发送成功`
    ElMessage.success(lastTestMessage.value)
  } catch (error) {
    lastTestMessage.value = `测试失败：${error?.message || '未知错误'}`
    ElMessage.error(lastTestMessage.value)
  } finally {
    testingChannel.value = ''
  }
}

onMounted(() => {
  loadContact()
})
</script>

<style scoped>
.notification-page{display:grid;gap:1.25rem}.notification-hero{background:linear-gradient(135deg,#fffdf6 0%,#edf8ec 100%)}.notification-body-grid{display:grid;grid-template-columns:minmax(0,1.25fr) minmax(19rem,.75fr);gap:1.25rem;align-items:start}.notification-form-panel,.notification-rules-panel{min-width:0}.account-chip{display:inline-flex;align-items:center;border-radius:999px;background:#f3eddb;color:#725d42;padding:.45rem .75rem;font-size:.76rem;font-weight:750}.field-help{margin-top:.35rem;color:var(--color-ui-subtext);font-size:.75rem}.form-actions{display:flex;flex-wrap:wrap;gap:.65rem}.delivery-preview{display:flex;align-items:center;gap:.9rem;margin-top:.7rem;padding:1rem}.delivery-icon{display:grid;width:3rem;height:3rem;flex:0 0 auto;place-items:center;border-radius:17px;background:#e4f7f3;color:#158f84;font-size:1.25rem}.delivery-preview>div:last-child{display:grid;gap:.18rem;min-width:0}.delivery-preview span{color:var(--color-ui-subtext);font-size:.72rem}.delivery-preview strong{color:var(--color-ui-text);font-size:.86rem}.rule-list{display:grid;gap:.75rem}.rule-item{display:grid;grid-template-columns:auto 1fr;gap:.8rem;padding:.9rem;border:1px solid var(--color-ui-border);border-radius:17px;background:#fffdf7}.rule-item>span{display:grid;width:2.25rem;height:2.25rem;place-items:center;border-radius:13px;background:#fff4d6;color:#ad7c08;font-size:.72rem;font-weight:900}.rule-item strong{color:var(--color-ui-text);font-size:.86rem}.rule-item p{margin:.2rem 0 0;color:var(--color-ui-subtext);font-size:.75rem;line-height:1.55}.saved-contact{display:grid;gap:.2rem;margin:1rem 0 0;padding:.9rem 1rem;border-radius:16px;background:#f3eddb}.saved-contact span{color:var(--color-ui-subtext);font-size:.72rem}.saved-contact strong{overflow-wrap:anywhere;color:var(--color-ui-text);font-size:.84rem}
@media(max-width:900px){.notification-body-grid{grid-template-columns:1fr}}
</style>
