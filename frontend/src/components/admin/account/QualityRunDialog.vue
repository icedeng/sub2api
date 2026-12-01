<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { qualityApi, qualityError, qualityTime, type QualityAccount, type QualityPreview, type QualityQuestion } from '@/api/admin/wayvia-quality'

const props = defineProps<{
  accounts: QualityAccount[]
  questions: QualityQuestion[]
  scheduled: boolean
  timezone: string
  repeat?: { questionId: number; version: number; model: string; effort: string }
}>()
const emit = defineEmits<{ close: []; saved: [batchId?: string] }>()
const presets = [['5', '5分钟'], ['10', '10分钟'], ['15', '15分钟'], ['30', '30分钟'], ['60', '1小时'], ['360', '6小时'], ['custom', '自定义']]
const basis = props.scheduled && props.accounts.length === 1 ? props.accounts[0] : undefined
const enabled = ref(basis?.enabled ?? true)
const option = ref(basis?.interval_option || '60')
const customValue = ref(basis?.interval_minutes || 60)
const customUnit = ref(1)
const model = ref(basis?.model || props.repeat?.model || '')
const effort = ref(basis?.effort || props.repeat?.effort || '')
const enabledQuestions = computed(() => props.questions.filter(q => q.enabled))
const initialQuestions = basis?.question_ids.length ? basis.question_ids : props.repeat ? [props.repeat.questionId] : [enabledQuestions.value[0]?.id]
const questionIds = ref(enabledQuestions.value.filter(q => initialQuestions.includes(q.id)).map(q => q.id))
const models = ref<string[]>([])
const preview = ref<QualityPreview>()
const error = ref('')
const busy = ref(false)
const batchId = makeBatchId()
const interval = computed(() => option.value === 'custom' ? customValue.value * customUnit.value : Number(option.value))
const validTargets = computed(() => (preview.value?.targets || []).filter(target => !target.reason))
const invalidTargets = computed(() => (preview.value?.targets || []).filter(target => target.reason))
const effortOptions = computed(() => {
  const targets = preview.value?.targets.filter(target => !target.reason || target.efforts?.length) || []
  return (targets[0]?.efforts || []).filter(level => targets.every(target => target.efforts?.includes(level)))
})
const repeatQuestion = computed(() => enabledQuestions.value.find(q => q.id === props.repeat?.questionId))
const showConfig = computed(() => !props.scheduled || enabled.value)
const ready = computed(() => !showConfig.value || (!!model.value.trim() && questionIds.value.length > 0 &&
  (!props.scheduled || (Number.isInteger(interval.value) && interval.value >= 1 && interval.value <= 525600)) &&
  props.accounts.length * questionIds.value.length <= 100))
let previewRevision = 0

function makeBatchId() {
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  bytes[6] = (bytes[6] & 15) | 64
  bytes[8] = (bytes[8] & 63) | 128
  const hex = Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('')
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
}

function form(accountIds = props.accounts.map(a => a.account_id)) {
  return { account_ids: accountIds, question_ids: [...questionIds.value], model: model.value.trim(), effort: effort.value,
    enabled: enabled.value, interval_minutes: interval.value, interval_option: option.value }
}

watch(model, (value, oldValue) => { if (oldValue && value !== oldValue) effort.value = '' }, { flush: 'sync' })
watch([model, effort, questionIds, enabled, option, customValue, customUnit], (_, __, onCleanup) => {
  preview.value = undefined
  error.value = ''
  const revision = ++previewRevision
  if (!ready.value) return
  const timer = setTimeout(async () => {
    try {
      const result = await qualityApi.preview(form(), props.scheduled)
      if (revision === previewRevision) preview.value = result
    } catch (err) {
      if (revision === previewRevision) error.value = qualityError(err)
    }
  }, 220)
  onCleanup(() => { clearTimeout(timer); previewRevision++ })
}, { deep: true, immediate: true })

onMounted(async () => {
  const accountId = props.accounts[0]?.account_id
  if (!accountId) return
  try {
    models.value = await qualityApi.models(accountId)
    if (!model.value && models.value.length) {
      model.value = models.value.includes('gpt-5.4') ? 'gpt-5.4' : models.value[0]
    }
  } catch {
    // A configured model can still be entered when the upstream omits its catalog.
  }
})

async function submit() {
  if (busy.value || !ready.value || !validTargets.value.length) return
  busy.value = true
  error.value = ''
  try {
    const data = form(validTargets.value.map(target => target.account_id))
    if (props.scheduled) {
      await qualityApi.saveSchedule(data)
      emit('saved')
    } else {
      const batch = await qualityApi.submit(data, batchId)
      emit('saved', batch.id)
    }
  } catch (err) {
    error.value = qualityError(err)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <BaseDialog
    :show="true"
    :title="scheduled ? '定时设置' : '发起降智检测'"
    width="wide"
    panel-class="h-[min(44rem,90dvh)] [&>.modal-body]:[scrollbar-gutter:stable]"
    @close="!busy && emit('close')"
  >
    <form id="quality-run-form" class="space-y-4 text-sm" @submit.prevent="submit">
      <p class="break-words text-gray-500 dark:text-gray-400">{{ accounts.map(a => a.name).join('、') }}</p>
      <label v-if="scheduled" class="flex items-center gap-2">
        <input v-model="enabled" type="checkbox" class="rounded text-primary-600" :disabled="busy" />启用定时检测
      </label>
      <p v-if="scheduled && accounts.length > 1" class="text-amber-700 dark:text-amber-400">保存后将覆盖所列可配置账号的定时设置。</p>
      <div v-if="repeat && !repeatQuestion" class="text-amber-700 dark:text-amber-400">原题目已停用或删除，请重新选择。</div>
      <div v-else-if="repeat && repeatQuestion?.version !== repeat.version" class="text-amber-700 dark:text-amber-400">题目已修改，本次使用当前版本。</div>
      <template v-if="showConfig">
        <div v-if="scheduled" class="flex flex-wrap items-end gap-3">
          <label class="space-y-1"><span class="input-label">检测间隔</span>
            <select v-model="option" class="input" :disabled="busy">
              <option v-for="[id, label] in presets" :key="id" :value="id">{{ label }}</option>
            </select>
          </label>
          <template v-if="option === 'custom'">
            <label class="space-y-1"><span class="input-label">自定义间隔</span>
              <input v-model.number="customValue" type="number" min="1" :max="Math.floor(525600 / customUnit)" step="1" required class="input max-w-32" :disabled="busy" />
            </label>
            <label class="space-y-1"><span class="input-label">单位</span>
              <select v-model.number="customUnit" class="input" :disabled="busy"><option :value="1">分钟</option><option :value="60">小时</option></select>
            </label>
          </template>
        </div>
        <fieldset>
          <legend class="input-label">检测题目</legend>
          <div v-if="enabledQuestions.length" class="grid max-h-40 gap-2 overflow-auto rounded-md border border-gray-200 p-3 sm:grid-cols-2 dark:border-dark-600">
            <label v-for="question in enabledQuestions" :key="question.id" class="flex items-start gap-2">
              <input v-model="questionIds" type="checkbox" class="mt-0.5 rounded text-primary-600" :value="question.id" :disabled="busy" />
              <span>{{ question.name }}</span>
            </label>
          </div>
          <p v-else class="text-gray-500">题库中暂无启用题目。</p>
        </fieldset>
        <div class="grid gap-3 sm:grid-cols-2">
          <label class="space-y-1"><span class="input-label">检测模型</span>
            <input v-model="model" list="quality-model-options" class="input" required maxlength="200" :disabled="busy" placeholder="选择或输入模型 ID" />
            <datalist id="quality-model-options"><option v-for="id in models" :key="id" :value="id" /></datalist>
          </label>
          <label v-if="effortOptions.length || effort" class="space-y-1"><span class="input-label">推理强度</span>
            <select v-model="effort" class="input" :disabled="busy">
              <option value="">上游默认</option><option v-for="level in effortOptions" :key="level" :value="level">{{ level }}</option>
            </select>
          </label>
        </div>
      </template>
      <p v-if="!ready && accounts.length * questionIds.length > 100" class="text-amber-700 dark:text-amber-400">单批最多 100 个请求，请减少账号或题目。</p>
      <div v-if="preview" class="space-y-2 rounded-md border border-gray-200 p-3 dark:border-dark-600">
        <p v-if="validTargets.length" class="break-words">
          {{ scheduled ? '将保存' : '将检测' }} {{ validTargets.length }} 个账号<span v-if="showConfig">，{{ scheduled ? '每轮' : '预计' }} {{ preview.request_count }} 个请求</span>。
          {{ validTargets.map(t => t.name || `#${t.account_id}`).join('、') }}
        </p>
        <p v-if="preview.next_at && validTargets.length">预计下次检测 {{ qualityTime(preview.next_at, timezone) }}</p>
        <ul v-if="invalidTargets.length" class="space-y-1 text-amber-700 dark:text-amber-400">
          <li v-for="target in invalidTargets" :key="target.account_id">{{ target.name || `#${target.account_id}` }}：{{ target.reason }}</li>
        </ul>
      </div>
      <p v-if="error" class="text-red-600 dark:text-red-400" role="alert">{{ error }}</p>
    </form>
    <template #footer>
      <button class="btn btn-secondary" :disabled="busy" @click="emit('close')">取消</button>
      <button type="submit" form="quality-run-form" class="btn btn-primary" :disabled="busy || !ready || !validTargets.length">
        {{ busy ? '提交中…' : scheduled ? '保存设置' : '开始检测' }}
      </button>
    </template>
  </BaseDialog>
</template>
