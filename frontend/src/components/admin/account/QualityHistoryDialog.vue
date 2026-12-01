<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Pagination from '@/components/common/Pagination.vue'
import {
  qualityApi, qualityDuration, qualityError, qualityErrorLabel, qualityMethods, qualityRunReason, qualitySources, qualityStates, qualityTime, qualityVerdicts,
  type QualityAccount, type QualityRun, type QualityRunDetail,
} from '@/api/admin/wayvia-quality'

const props = defineProps<{ account: QualityAccount; timezone: string }>()
const emit = defineEmits<{ close: []; changed: []; repeat: [run: QualityRun] }>()
const page = ref(1)
const total = ref(0)
const rows = ref<QualityRun[]>([])
const opened = ref<number>()
const detail = ref<QualityRunDetail>()
const note = ref('')
const verdict = ref('')
const error = ref('')
const loading = ref(true)
const busy = ref(false)
let timer: ReturnType<typeof setInterval>
let revision = 0

function stamp(value: string | null | undefined) { return qualityTime(value, props.timezone) }
function pending(row: QualityRun) { return row.state === 'queued' || row.state === 'running' }

async function load(quiet = false) {
  const request = ++revision
  if (!quiet) loading.value = true
  try {
    const result = await qualityApi.history(props.account.account_id, page.value)
    if (request !== revision) return
    rows.value = result.items
    total.value = result.total
    if (!busy.value && opened.value && detail.value && pending(detail.value)) {
      const id = opened.value
      const fresh = await qualityApi.run(id)
      if (request === revision && opened.value === id) detail.value = fresh
    }
    if (!quiet) error.value = ''
  } catch (err) {
    if (request === revision && !quiet) error.value = qualityError(err)
  } finally {
    if (request === revision) loading.value = false
  }
}

async function expand(id: number) {
  if (busy.value) return
  if (opened.value === id) { opened.value = undefined; detail.value = undefined; return }
  opened.value = id
  detail.value = undefined
  error.value = ''
  try {
    const result = await qualityApi.run(id)
    if (opened.value !== id) return
    detail.value = result
    verdict.value = result.manual_verdict
    note.value = result.manual_note
  } catch (err) {
    if (opened.value === id) error.value = qualityError(err)
  }
}

async function mutate(action: () => Promise<unknown>) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await action()
    if (opened.value) detail.value = await qualityApi.run(opened.value)
    await load()
    emit('changed')
  } catch (err) {
    error.value = qualityError(err)
  } finally {
    busy.value = false
  }
}

onMounted(() => {
  void load()
  timer = setInterval(() => { if (document.visibilityState === 'visible' && !busy.value && !loading.value) void load(true) }, 4000)
})
onUnmounted(() => { clearInterval(timer); revision++ })
</script>

<template>
  <BaseDialog :show="true" :title="`${account.name} · 检测历史`" width="extra-wide" @close="!busy && emit('close')">
    <p v-if="account.deleted || account.removed" class="mb-3 text-sm text-amber-700 dark:text-amber-400">
      {{ account.deleted ? '账号已删除' : '账号已移出检测列表' }}
    </p>
    <p v-if="error" class="mb-3 text-sm text-red-600 dark:text-red-400" role="alert">{{ error }}</p>
    <div class="overflow-x-auto">
      <table class="w-full min-w-[960px] text-left text-sm">
        <thead class="bg-gray-50 text-gray-600 dark:bg-dark-700 dark:text-gray-300">
          <tr><th v-for="name in ['题目','模型 / 强度','来源','状态','判定','提交时间','返回时间','用时','操作']" :key="name" scope="col" class="px-3 py-2 font-medium">{{ name }}</th></tr>
        </thead>
        <tbody class="divide-y divide-gray-200 dark:divide-dark-700">
          <template v-for="row in rows" :key="row.id">
            <tr>
              <td class="px-3 py-2">{{ row.question_name }}</td><td class="px-3 py-2">{{ row.model }}<span class="block text-xs text-gray-500">{{ row.effort || '上游默认' }}</span></td>
              <td class="px-3 py-2">{{ qualitySources[row.source] }}</td><td class="px-3 py-2">{{ qualityStates[row.state] }}</td>
              <td class="px-3 py-2">
                {{ qualityVerdicts[row.verdict] }}
                <span class="block max-w-56 break-words text-xs text-gray-500 empty:hidden dark:text-gray-400">{{ qualityRunReason(row) }}</span>
              </td>
              <td class="whitespace-nowrap px-3 py-2">{{ stamp(row.submitted_at) }}</td><td class="whitespace-nowrap px-3 py-2">{{ stamp(row.returned_at) }}</td>
              <td class="whitespace-nowrap px-3 py-2">{{ qualityDuration(row.duration_ms) }}</td>
              <td class="whitespace-nowrap px-3 py-2"><button class="btn btn-ghost btn-sm text-primary-600" :aria-expanded="opened === row.id" @click="expand(row.id)">详情</button></td>
            </tr>
            <tr v-if="opened === row.id">
              <td colspan="9" class="bg-gray-50 p-4 dark:bg-dark-700/50">
                <div v-if="detail?.id === row.id" class="space-y-4">
                  <dl class="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
                    <div><dt class="text-gray-500">提交时的账号</dt><dd>{{ detail.account_name }}</dd></div>
                    <div><dt class="text-gray-500">请求模型 / 强度</dt><dd>{{ detail.upstream_model }} / {{ detail.effort || '上游默认' }}</dd></div>
                    <div><dt class="text-gray-500">批次</dt><dd class="break-all font-mono text-xs">{{ detail.batch_id }}</dd></div>
                    <div><dt class="text-gray-500">提交时间</dt><dd>{{ stamp(detail.submitted_at) }}</dd></div>
                    <div><dt class="text-gray-500">请求开始</dt><dd>{{ stamp(detail.started_at) }}</dd></div>
                    <div><dt class="text-gray-500">返回时间</dt><dd>{{ stamp(detail.returned_at) }}</dd></div>
                    <div><dt class="text-gray-500">任务结束</dt><dd>{{ stamp(detail.finished_at) }}</dd></div>
                    <div><dt class="text-gray-500">用时</dt><dd>{{ qualityDuration(detail.duration_ms) }}</dd></div>
                    <div v-if="detail.source === 'scheduled'"><dt class="text-gray-500">计划触发</dt><dd>{{ stamp(detail.planned_at) }}</dd></div>
                    <div><dt class="text-gray-500">判定方式 / 题目版本</dt><dd>{{ qualityMethods[detail.question.method] }} / {{ detail.question.version }}</dd></div>
                    <div><dt class="text-gray-500">标准答案</dt><dd class="break-all">{{ detail.question.expected || '—' }}</dd></div>
                    <div><dt class="text-gray-500">提取答案</dt><dd class="break-all">{{ detail.answer || '—' }}</dd></div>
                  </dl>
                  <div class="space-y-1">
                    <p>自动判定 {{ qualityVerdicts[detail.auto_verdict] }}<span v-if="detail.reason"> · {{ detail.reason }}</span></p>
                    <p v-if="detail.error_kind">错误类别 {{ qualityErrorLabel(detail.error_kind) }}</p>
                    <p>Token 用量 <span class="break-all">{{ detail.usage ? Object.entries(detail.usage).map(([key, value]) => `${key} ${value}`).join(' · ') : '未提供' }}</span></p>
                  </div>
                  <div v-for="[title, content] in [['题目', detail.question.prompt], ['补充指令', detail.question.instructions], ['原始回答', detail.output || '—']]" :key="title">
                    <div v-if="content">
                      <h4 class="mb-1 font-medium">{{ title }}</h4>
                      <pre class="max-h-72 overflow-auto whitespace-pre-wrap break-all rounded-md border border-gray-200 p-3 text-xs dark:border-dark-600">{{ content }}</pre>
                    </div>
                  </div>
                  <form v-if="detail.auto_verdict === 'pending'" class="space-y-2" @submit.prevent="mutate(() => qualityApi.review(row.id, verdict, note))">
                    <p v-if="detail.manual_by">人工判定 {{ qualityVerdicts[detail.manual_verdict] }} · {{ detail.manual_name || `管理员 #${detail.manual_by}` }} · {{ stamp(detail.manual_at) }}</p>
                    <div class="flex flex-wrap gap-2">
                      <select v-model="verdict" class="input w-auto" aria-label="人工判定" required :disabled="busy">
                        <option value="" disabled>人工判定</option><option value="pass">通过</option><option value="fail">未通过</option>
                      </select>
                      <input v-model="note" class="input min-w-40 flex-1" maxlength="600" placeholder="人工判定备注" aria-label="人工判定备注" :disabled="busy" />
                      <button class="btn btn-primary btn-sm" :disabled="busy || !verdict">保存判定</button>
                    </div>
                  </form>
                  <div class="flex flex-wrap gap-2">
                    <button v-if="pending(row)" class="btn btn-secondary btn-sm" :disabled="busy" @click="mutate(() => qualityApi.cancel(row.batch_id))">停止该批次</button>
                    <button v-if="!account.deleted && !account.removed" class="btn btn-secondary btn-sm" :disabled="busy" @click="emit('repeat', row)">再次检测</button>
                  </div>
                </div>
                <div v-else-if="!error">正在加载详情…</div>
              </td>
            </tr>
          </template>
          <tr v-if="!rows.length"><td colspan="9" class="p-5 text-gray-500">{{ loading ? '加载中…' : '暂无检测历史' }}</td></tr>
        </tbody>
      </table>
    </div>
    <Pagination v-if="total > 10" :page="page" :page-size="10" :total="total" :show-page-size-selector="false"
      @update:page="page = $event; opened = undefined; detail = undefined; load()" />
  </BaseDialog>
</template>
