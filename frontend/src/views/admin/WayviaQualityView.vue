<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import DataTable from '@/components/common/DataTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import Icon from '@/components/icons/Icon.vue'
import QualityRunDialog from '@/components/admin/account/QualityRunDialog.vue'
import QualityAccountPicker from '@/components/admin/account/QualityAccountPicker.vue'
import QualityHistoryDialog from '@/components/admin/account/QualityHistoryDialog.vue'
import { useAppStore } from '@/stores/app'
import {
  qualityApi, qualityDuration, qualityError, qualityMethods, qualityRunReason, qualitySources, qualityStates, qualityTime, qualityVerdicts,
  type QualityAccount, type QualityQuestion, type QualityRun,
} from '@/api/admin/wayvia-quality'

const app = useAppStore()
const tabs = [['accounts', '检测账号'], ['results', '检测结果'], ['questions', '题库管理']] as const
type Tab = typeof tabs[number][0]
const tab = ref<Tab>('accounts')
const timezone = ref('UTC')
const questions = ref<QualityQuestion[]>([])
const rows = ref<QualityAccount[]>([])
const picked = ref<number[]>([])
const selected = computed(() => rows.value.filter(row => picked.value.includes(row.account_id)))
const page = ref(1)
const size = ref(20)
const total = ref(0)
const search = ref('')
const scope = ref('active')
const modelFilter = ref('')
const verdictFilter = ref('')
const sourceFilter = ref('')
const loading = ref(true)
const busy = ref(false)
const error = ref('')
const dialogError = ref('')
const chooseAccounts = ref(false)
const edit = ref<QualityQuestion>()
const historyAccount = ref<QualityAccount>()
const action = ref<{ accounts: QualityAccount[]; scheduled: boolean; repeat?: { questionId: number; version: number; model: string; effort: string } }>()
const confirm = ref<{ title: string; message: string; run: () => Promise<void> }>()
const latestBatch = ref('')
let version = 0
let timer: ReturnType<typeof setInterval>

const actionsColumn = { key: 'actions', label: '操作' }
const schedulingColumn = { key: 'schedulable', label: '调度开关' }
const accountIdColumn = { key: 'account_id', label: '账号 ID' }
const questionColumns = [
  { key: 'name', label: '题目名称' }, { key: 'kind', label: '类型' }, { key: 'method', label: '判定方式' },
  { key: 'source', label: '来源' }, { key: 'enabled', label: '状态' }, { key: 'updated_at', label: '更新时间' }, actionsColumn,
]
const accountColumns = [
  { key: 'name', label: '账号' }, accountIdColumn, { key: 'platform', label: '平台 / 类型' }, { key: 'groups', label: '分组' },
  { key: 'status', label: '账号状态' }, schedulingColumn, { key: 'enabled', label: '定时检测' },
  { key: 'interval_minutes', label: '检测间隔' }, { key: 'next_at', label: '下次检测时间' }, actionsColumn,
]
const resultColumns = [
  { key: 'name', label: '账号' }, accountIdColumn, schedulingColumn, { key: 'question', label: '最近题目' }, { key: 'model', label: '模型' },
  { key: 'source', label: '来源' }, { key: 'state', label: '执行状态' }, { key: 'verdict', label: '判定结果' },
  { key: 'reason', label: '结果原因' },
  { key: 'duration', label: '用时' }, { key: 'submitted_at', label: '提交时间' }, actionsColumn,
]
const statusLabels: Record<string, string> = { active: '正常', inactive: '停用', disabled: '停用', error: '异常', deleted: '账号已删除' }
const tones: Record<string, string> = {
  active: 'badge-success', error: 'badge-danger',
  pass: 'badge-success', fail: 'badge-danger', failed: 'badge-danger', completed: 'badge-success',
  pending: 'badge-warning', unknown: 'badge-warning', running: 'badge-primary', queued: 'badge-primary',
}
const rowAction = 'inline-flex min-h-9 flex-col items-center justify-center gap-0.5 rounded-lg px-2 py-1 text-xs text-gray-500 transition-colors hover:bg-gray-100 hover:text-primary-600 disabled:opacity-50 dark:text-gray-400 dark:hover:bg-dark-700 dark:hover:text-primary-400'
const dangerAction = 'hover:!bg-red-50 hover:!text-red-600 dark:hover:!bg-red-900/20 dark:hover:!text-red-400'

function stamp(value: string | null | undefined) { return qualityTime(value, timezone.value) }
function intervalLabel(a: QualityAccount) {
  const n = a.interval_minutes
  return n >= 60 && n % 60 === 0 ? `${n / 60}小时` : `${n}分钟`
}

async function loadQuestions() { questions.value = await qualityApi.questions() }
async function load(quiet = false) {
  const request = ++version
  const currentTab = tab.value
  if (!quiet) loading.value = true
  try {
    if (currentTab === 'questions') {
      await loadQuestions()
    } else {
      const results = currentTab === 'results'
      const result = await qualityApi.accounts({ page: page.value, page_size: size.value, search: search.value.trim(),
        scope: results ? scope.value : 'active', model: results ? modelFilter.value.trim() : '',
        verdict: results ? verdictFilter.value : '', source: results ? sourceFilter.value : '' }, results)
      if (request !== version) return
      rows.value = result.items
      total.value = result.total
      if (page.value > 1 && (page.value - 1) * size.value >= result.total) {
        page.value = Math.max(1, Math.ceil(result.total / size.value))
        return
      }
    }
    if (request === version && !quiet) error.value = ''
  } catch (err) {
    if (request === version && !quiet) error.value = qualityError(err)
  } finally {
    if (request === version) loading.value = false
  }
}

watch([tab, page, size, search, scope, modelFilter, verdictFilter, sourceFilter], (_, __, onCleanup) => {
  ++version
  const refresh = setTimeout(() => { void load() }, 160)
  onCleanup(() => clearTimeout(refresh))
}, { immediate: true })

function switchTab(next: Tab) {
  if (tab.value === next) return
  tab.value = next
  page.value = 1
  search.value = ''
  picked.value = []
  rows.value = []
  total.value = 0
  error.value = ''
  loading.value = true
}

function setPage(next: number) { page.value = next; picked.value = [] }

function questionEditor(q?: QualityQuestion, copy = false) {
  dialogError.value = ''
  edit.value = q
    ? { ...q, id: copy ? 0 : q.id, name: copy ? `${q.name}（副本）` : q.name }
    : { id: 0, name: '', kind: '', prompt: '', instructions: '', method: 'text', expected: '', source: '', notes: '', enabled: true, version: 0, updated_at: '' }
}

async function write(work: () => Promise<unknown>, message: string, insideDialog = false) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  dialogError.value = ''
  try {
    await work()
    app.showSuccess(message)
    await load()
  } catch (err) {
    if (insideDialog) dialogError.value = qualityError(err)
    else error.value = qualityError(err)
  } finally {
    busy.value = false
  }
}

function saveQuestion() {
  const q = edit.value
  if (q) void write(async () => { await qualityApi.saveQuestion(q); edit.value = undefined }, '题目已保存', true)
}

function deleteQuestion(q: QualityQuestion) {
  confirm.value = { title: '删除题目', message: `确定删除“${q.name}”？历史检测仍保留当时的题目。`,
    run: () => write(() => qualityApi.deleteQuestion(q.id), '题目已删除') }
}

function removeAccounts(accounts: QualityAccount[]) {
  confirm.value = { title: '移出检测列表', message: `确定移出 ${accounts.length} 个账号？相关定时检测将关闭，历史结果会保留。`,
    run: () => write(async () => { await qualityApi.setAccounts(accounts.map(a => a.account_id), true); picked.value = [] }, '账号已移出') }
}

function stopBatch() {
  const id = latestBatch.value
  if (!id) return
  confirm.value = { title: '停止检测批次', message: '确定停止这个批次的剩余任务？已完成结果会保留。',
    run: () => write(async () => { await qualityApi.cancel(id); latestBatch.value = '' }, '已请求停止批次') }
}

async function openRun(accounts: QualityAccount[], scheduled = false, run?: QualityRun) {
  if (!accounts.length || busy.value) return
  if (accounts.some(a => a.removed || a.deleted)) {
    error.value = '原账号已移出或删除，请选择其他检测账号。'
    return
  }
  busy.value = true
  try {
    await loadQuestions()
    historyAccount.value = undefined
    action.value = { accounts, scheduled, repeat: run && { questionId: run.question_id, version: run.question_version, model: run.model, effort: run.effort } }
  } catch (err) {
    error.value = qualityError(err)
  } finally {
    busy.value = false
  }
}

function actionSaved(batch?: string) {
  action.value = undefined
  if (batch) {
    latestBatch.value = batch
    if (tab.value !== 'results') switchTab('results')
    else page.value = 1
    app.showSuccess('检测已提交')
  } else {
    app.showSuccess('定时设置已保存')
  }
  void load()
}

onMounted(async () => {
  timer = setInterval(() => {
    if (tab.value !== 'questions' && document.visibilityState === 'visible' && !loading.value && !busy.value) void load(true)
  }, 4000)
  try { timezone.value = (await qualityApi.info()).timezone } catch (err) { error.value = qualityError(err) }
})
onUnmounted(() => { clearInterval(timer); version++ })
</script>

<template>
  <AppLayout>
    <TablePageLayout>
      <template #actions>
      <div class="flex flex-wrap items-center justify-between gap-3">
        <nav class="flex flex-wrap gap-1 border-b border-gray-200 dark:border-dark-700" aria-label="降智检测">
          <button v-for="[id, name] in tabs" :key="id" type="button"
            class="border-b-2 px-4 py-2 text-sm font-medium"
            :class="tab === id ? 'border-primary-600 text-primary-600 dark:text-primary-400' : 'border-transparent text-gray-600 hover:text-gray-900 dark:text-gray-400 dark:hover:text-white'"
            :aria-current="tab === id ? 'page' : undefined" @click="switchTab(id)">{{ name }}</button>
        </nav>
        <button type="button" class="btn btn-secondary btn-sm" title="刷新" aria-label="刷新" :disabled="loading" @click="load()"><Icon name="refresh" size="sm" /></button>
      </div>
      <p v-if="error" class="text-sm text-red-600 dark:text-red-400" role="alert">{{ error }}</p>
      </template>
      <template #filters>
      <div v-if="tab === 'questions'" class="flex justify-end">
        <button class="btn btn-primary gap-2" @click="questionEditor()"><Icon name="plus" size="sm" />新增题目</button>
      </div>
      <div v-else class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex flex-wrap gap-2">
          <input v-model="search" class="input w-44" placeholder="搜索账号名称" aria-label="账号名称" @input="setPage(1)" />
          <template v-if="tab === 'results'">
            <select v-model="scope" class="input w-auto" aria-label="账号范围" @change="setPage(1)">
              <option value="active">已纳入</option><option value="removed">已移出 / 删除</option><option value="all">全部账号</option>
            </select>
            <input v-model="modelFilter" class="input w-40" placeholder="模型 ID" aria-label="模型 ID" @input="setPage(1)" />
            <select v-model="verdictFilter" class="input w-auto" aria-label="判定结果" @change="setPage(1)">
              <option value="">全部判定</option><option v-for="code in (['pass','fail','unknown','pending'] as const)" :key="code" :value="code">{{ qualityVerdicts[code] }}</option>
            </select>
            <select v-model="sourceFilter" class="input w-auto" aria-label="触发来源" @change="setPage(1)">
              <option value="">全部来源</option><option value="manual">手动</option><option value="scheduled">定时</option>
            </select>
          </template>
        </div>
        <div v-if="tab === 'accounts'" class="flex flex-wrap gap-2">
          <button v-if="selected.length" class="btn btn-secondary" :disabled="busy" @click="openRun(selected)">批量检测（{{ selected.length }}）</button>
          <button v-if="selected.length" class="btn btn-secondary" :disabled="busy" @click="openRun(selected, true)">批量定时设置</button>
          <button v-if="selected.length" class="btn btn-secondary" :disabled="busy" @click="removeAccounts(selected)">批量移出</button>
          <button class="btn btn-primary gap-2" @click="chooseAccounts = true"><Icon name="plus" size="sm" />添加账号</button>
        </div>
        <button v-else-if="latestBatch" class="btn btn-secondary" :disabled="busy" @click="stopBatch">停止刚提交的批次</button>
      </div>
      </template>
      <template #table>
        <DataTable v-if="tab === 'questions'" :columns="questionColumns" :data="questions" row-key="id"
          :loading="loading && !questions.length" :expandable-actions="false">
          <template #cell-name="{ value }"><span class="inline-block max-w-64 whitespace-normal break-words font-medium text-gray-900 dark:text-white">{{ value }}</span></template>
          <template #cell-method="{ row }">{{ qualityMethods[(row as QualityQuestion).method] }}</template>
          <template #cell-source="{ value }"><span :title="value" class="inline-block max-w-48 truncate align-middle">{{ value }}</span></template>
          <template #cell-enabled="{ value }"><span class="badge" :class="value ? 'badge-success' : 'badge-gray'">{{ value ? '已启用' : '已停用' }}</span></template>
          <template #cell-updated_at="{ value }"><span class="tabular-nums">{{ stamp(value) }}</span></template>
          <template #cell-actions="{ row }">
            <div class="flex flex-wrap items-center gap-1">
              <button type="button" :class="rowAction" @click="questionEditor(row)"><Icon name="edit" size="sm" />编辑</button>
              <button type="button" :class="rowAction" @click="questionEditor(row, true)"><Icon name="copy" size="sm" />复制</button>
              <button type="button" :class="rowAction" :disabled="busy" @click="write(() => qualityApi.saveQuestion({ ...row, enabled: !row.enabled }), row.enabled ? '题目已停用' : '题目已启用')">
                <Icon :name="row.enabled ? 'xCircle' : 'checkCircle'" size="sm" />{{ row.enabled ? '停用' : '启用' }}
              </button>
              <button type="button" :class="[rowAction, dangerAction]" @click="deleteQuestion(row)"><Icon name="trash" size="sm" />删除</button>
            </div>
          </template>
          <template #empty>暂无题目</template>
        </DataTable>
        <DataTable v-else :key="tab" :columns="tab === 'accounts' ? accountColumns : resultColumns" :data="rows"
          row-key="account_id" :loading="loading && !rows.length" :selectable="tab === 'accounts'" :expandable-actions="false"
          :selected-keys="picked" :selection-label="row => `选择 ${row.name}（#${row.account_id}）`"
          :clickable-rows="tab === 'results'" @update:selected-keys="picked = $event.map(Number)" @row-click="historyAccount = $event">
          <template #cell-name="{ row }">
            <div class="inline-block max-w-52 whitespace-normal break-words font-medium">
              <button v-if="tab === 'results'" class="text-primary-600 dark:text-primary-400" @click.stop="historyAccount = row">{{ row.name }}</button>
              <span v-else class="text-gray-900 dark:text-white">{{ row.name }}</span>
              <span v-if="row.deleted || row.removed" class="block text-xs font-normal text-gray-500 dark:text-gray-400">{{ row.deleted ? '账号已删除' : '已移出' }}</span>
            </div>
          </template>
          <template #cell-account_id="{ value }"><span class="font-mono text-xs text-gray-500 dark:text-gray-400">#{{ value }}</span></template>
          <template #cell-platform="{ row }">{{ row.platform }} / {{ row.type }}</template>
          <template #cell-groups="{ value }"><span class="inline-block max-w-40 whitespace-normal break-words">{{ value.join('、') || '—' }}</span></template>
          <template #cell-status="{ value }"><span class="badge" :class="tones[value] || 'badge-gray'">{{ statusLabels[value] || value }}</span></template>
          <template #cell-schedulable="{ value }">
            <span v-if="value != null" class="badge" :class="value ? 'badge-success' : 'badge-gray'">{{ value ? '已开启' : '已关闭' }}</span>
            <span v-else>—</span>
          </template>
          <template #cell-enabled="{ row }">
            <span class="badge" :class="row.pause_reason ? 'badge-warning' : row.enabled ? 'badge-success' : 'badge-gray'">
              {{ row.pause_reason ? '已暂停' : row.enabled ? '已开启' : '已关闭' }}
            </span>
            <span v-if="row.pause_reason" class="block max-w-40 whitespace-normal text-xs text-gray-500 dark:text-gray-400">{{ row.pause_reason }}</span>
          </template>
          <template #cell-interval_minutes="{ row }">{{ row.enabled ? intervalLabel(row) : '—' }}</template>
          <template #cell-next_at="{ value }"><span class="tabular-nums">{{ stamp(value) }}</span></template>
          <template #cell-question="{ row }"><span class="inline-block max-w-48 whitespace-normal break-words">{{ row.latest?.question_name || '—' }}</span></template>
          <template #cell-model="{ row }">
            <span class="inline-block max-w-40 whitespace-normal break-all">{{ row.latest?.model || '—' }}</span>
            <span v-if="row.latest?.effort" class="block text-xs text-gray-500 dark:text-gray-400">{{ row.latest.effort }}</span>
          </template>
          <template #cell-source="{ row }">{{ row.latest ? qualitySources[(row as QualityAccount).latest!.source] : '—' }}</template>
          <template #cell-state="{ row }">
            <span class="badge" :class="tones[row.latest?.state] || 'badge-gray'">{{ row.latest ? qualityStates[(row as QualityAccount).latest!.state] : '未检测' }}</span>
          </template>
          <template #cell-verdict="{ row }">
            <span v-if="row.latest?.verdict" class="badge" :class="tones[row.latest.verdict] || 'badge-gray'">{{ qualityVerdicts[(row as QualityAccount).latest!.verdict] }}</span>
            <span v-else>—</span>
          </template>
          <template #cell-reason="{ row }">
            <span class="inline-block max-w-56 whitespace-normal break-words">{{ qualityRunReason(row.latest) || '—' }}</span>
          </template>
          <template #cell-duration="{ row }"><span class="tabular-nums">{{ qualityDuration(row.latest?.duration_ms) }}</span></template>
          <template #cell-submitted_at="{ row }"><span class="tabular-nums">{{ stamp(row.latest?.submitted_at) }}</span></template>
          <template #cell-actions="{ row }">
            <div v-if="tab === 'accounts'" class="flex flex-wrap items-center gap-1">
              <button type="button" :class="rowAction" :disabled="busy" @click="openRun([row])"><Icon name="play" size="sm" />检测</button>
              <button type="button" :class="rowAction" :disabled="busy" @click="openRun([row], true)"><Icon name="clock" size="sm" />定时设置</button>
              <button type="button" :class="[rowAction, dangerAction]" :disabled="busy" @click="removeAccounts([row])"><Icon name="trash" size="sm" />移出</button>
            </div>
            <div v-else class="flex flex-wrap items-center gap-1">
              <button type="button" :class="rowAction" @click.stop="historyAccount = row"><Icon name="clipboard" size="sm" />查看历史</button>
              <button v-if="!row.removed && !row.deleted" type="button" :class="rowAction" :disabled="busy" @click.stop="openRun([row], false, row.latest || undefined)">
                <Icon name="play" size="sm" />{{ row.latest ? '再次检测' : '检测' }}
              </button>
            </div>
          </template>
          <template #empty>{{ tab === 'accounts' ? '暂无检测账号' : '暂无匹配结果' }}</template>
        </DataTable>
      </template>
      <template v-if="tab !== 'questions' && total" #pagination>
        <Pagination :page="page" :page-size="size" :total="total" @update:page="setPage"
          @update:page-size="size = $event; setPage(1)" />
      </template>
    </TablePageLayout>

    <BaseDialog v-if="edit" :show="true" :title="edit.id ? '编辑题目' : '新增题目'" width="wide" @close="!busy && (edit = undefined)">
      <form id="quality-question-form" class="space-y-4" @submit.prevent="saveQuestion">
        <div class="grid gap-3 sm:grid-cols-2">
          <label><span class="input-label">题目名称</span><input v-model="edit.name" class="input" required maxlength="75" /></label>
          <label><span class="input-label">类型</span><input v-model="edit.kind" class="input" required maxlength="35" placeholder="例如 数学、逻辑、绘图" /></label>
        </div>
        <label class="block"><span class="input-label">题目内容</span><textarea v-model="edit.prompt" class="input" rows="5" required maxlength="7500" /></label>
        <details><summary class="cursor-pointer text-sm font-medium">补充指令</summary>
          <textarea v-model="edit.instructions" class="input mt-2" rows="2" aria-label="补充指令" maxlength="1200" />
        </details>
        <div class="grid gap-3 sm:grid-cols-2">
          <label><span class="input-label">判定方式</span><select v-model="edit.method" class="input"><option v-for="(name, code) in qualityMethods" :key="code" :value="code">{{ name }}</option></select></label>
          <label><span class="input-label">标准答案</span><textarea v-model="edit.expected" class="input" rows="2" :required="edit.method !== 'manual'" maxlength="2500" /></label>
        </div>
        <label class="flex items-center gap-2 text-sm"><input v-model="edit.enabled" type="checkbox" class="rounded text-primary-600" />启用题目</label>
        <label class="block"><span class="input-label">来源</span><input v-model="edit.source" class="input" maxlength="120" placeholder="自定义" /></label>
        <label class="block"><span class="input-label">备注</span><textarea v-model="edit.notes" class="input" rows="2" maxlength="600" /></label>
        <p v-if="dialogError" class="text-sm text-red-600 dark:text-red-400" role="alert">{{ dialogError }}</p>
      </form>
      <template #footer>
        <button class="btn btn-secondary" :disabled="busy" @click="edit = undefined">取消</button>
        <button type="submit" form="quality-question-form" class="btn btn-primary" :disabled="busy">保存</button>
      </template>
    </BaseDialog>
    <ConfirmDialog :show="!!confirm" :title="confirm?.title || ''" :message="confirm?.message || ''" danger
      @cancel="confirm = undefined" @confirm="confirm?.run(); confirm = undefined" />
    <QualityAccountPicker v-if="chooseAccounts" @close="chooseAccounts = false" @saved="chooseAccounts = false; load(); app.showSuccess('账号已添加')" />
    <QualityRunDialog v-if="action" v-bind="action" :questions="questions" :timezone="timezone" @close="action = undefined" @saved="actionSaved" />
    <QualityHistoryDialog v-if="historyAccount" :key="historyAccount.account_id" :account="historyAccount" :timezone="timezone"
      @close="historyAccount = undefined" @changed="load()" @repeat="historyAccount && openRun([historyAccount], false, $event)" />
  </AppLayout>
</template>
