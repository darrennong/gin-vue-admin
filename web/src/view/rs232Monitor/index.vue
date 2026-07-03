<template>
  <div class="rs232-monitor">
    <section class="workspace">
      <aside class="rail">
        <div>
          <p class="eyebrow">Firmware Upgrade</p>
          <h1>电池固件升级</h1>
        </div>

        <div class="relay-state" :class="{ online: status.running }">
          <span />
          {{ status.running ? '监听中' : '未监听' }}
        </div>

        <el-form class="relay-form" label-position="top">
          <el-form-item label="设备端 TCP 端口">
            <el-input v-model="form.deviceListen" placeholder=":4001" />
          </el-form-item>
          <div class="actions">
            <el-button type="primary" :icon="VideoPlay" @click="startRelay">启动监听</el-button>
            <el-button :icon="SwitchButton" @click="stopRelay">停止监听</el-button>
          </div>
        </el-form>

        <section class="direct-upgrade">
          <header>
            <h2>KEY0 自动升级</h2>
            <el-tag :type="upgrade.running ? 'warning' : upgrade.stage === 'completed' ? 'success' : savedBin.ready ? 'info' : 'danger'">
              {{ upgrade.running ? '升级中' : upgrade.stage === 'completed' ? '已完成' : savedBin.ready ? '待 KEY0' : '未保存' }}
            </el-tag>
          </header>

          <el-upload
            ref="uploadRef"
            drag
            :auto-upload="false"
            :limit="1"
            accept=".bin"
            :on-change="handleFileChange"
            :on-remove="handleFileRemove"
            :on-exceed="handleFileExceed"
          >
            <el-icon class="upload-icon"><UploadFilled /></el-icon>
            <div class="upload-text">拖入或选择 .bin 文件，保存后按设备 KEY0 启动</div>
          </el-upload>

          <el-form class="upgrade-options" label-position="top">
            <el-form-item label="主板地址">
              <el-input-number v-model="upgradeForm.address" :min="0" :max="255" controls-position="right" />
            </el-form-item>
          </el-form>

          <div class="actions">
            <el-button type="success" :icon="Upload" :disabled="upgrade.running" @click="saveUpgradeBin">
              保存到服务器
            </el-button>
            <el-button :icon="Close" :disabled="!upgrade.running" @click="cancelDirectUpgrade">
              取消
            </el-button>
          </div>

          <el-progress :percentage="upgrade.progress || 0" :stroke-width="10" />
          <dl class="upgrade-facts">
            <div>
              <dt>已保存</dt>
              <dd>{{ savedBin.fileName || selectedFile?.name || '-' }}</dd>
            </div>
            <div>
              <dt>大小</dt>
              <dd>{{ savedBin.size ? formatBytes(savedBin.size) : '-' }}</dd>
            </div>
            <div>
              <dt>阶段</dt>
              <dd>{{ stageText(upgrade.stage) }}</dd>
            </div>
            <div>
              <dt>协议</dt>
              <dd>{{ upgrade.protocol || savedBin.protocol || '-' }}</dd>
            </div>
            <div>
              <dt>地址</dt>
              <dd>{{ upgrade.address ?? savedBin.address ?? upgradeForm.address }}</dd>
            </div>
            <div>
              <dt>分片</dt>
              <dd>{{ upgrade.sentPackets || 0 }} / {{ upgrade.totalPackets || 0 }}</dd>
            </div>
            <div>
              <dt>响应</dt>
              <dd>{{ spacedHex(upgrade.lastResponse) || '-' }}</dd>
            </div>
          </dl>
        </section>

        <dl class="endpoint-list">
          <div>
            <dt>设备端</dt>
            <dd>{{ endpointText(status.device) }}</dd>
          </div>
          <div>
            <dt>启动方式</dt>
            <dd>KEY0 自动触发</dd>
          </div>
        </dl>
      </aside>

      <main class="main">
        <div class="metrics">
          <div class="metric">
            <span>KEY0 触发</span>
            <strong>{{ byteCount('device_key0') }}</strong>
          </div>
          <div class="metric">
            <span>服务器 -> 设备</span>
            <strong>{{ byteCount('server_to_device') }}</strong>
          </div>
          <div class="metric">
            <span>设备 -> 服务器</span>
            <strong>{{ byteCount('device_to_server') }}</strong>
          </div>
          <div class="metric">
            <span>已发送</span>
            <strong>{{ formatBytes(upgrade.sentBytes || 0) }}</strong>
          </div>
          <div class="metric">
            <span>最后错误</span>
            <strong>{{ upgrade.lastError || status.lastError || '-' }}</strong>
          </div>
        </div>

        <section class="frames">
          <header>
            <h2>通信包</h2>
            <span>{{ status.frames?.length || 0 }} 条</span>
          </header>
          <div class="frame-list">
            <article
              v-for="frame in status.frames"
              :key="`${frame.time}-${frame.direction}-${frame.hex}`"
              class="frame-row"
            >
              <div class="frame-meta">
                <b :class="frame.direction">{{ directionText(frame.direction) }}</b>
                <span>{{ frame.length }} bytes</span>
                <time>{{ formatTime(frame.time) }}</time>
              </div>
              <code>{{ spacedHex(frame.hex) }}{{ frame.truncated ? ' ...' : '' }}</code>
            </article>
            <el-empty v-if="!status.frames?.length" description="暂无通信包" />
          </div>
        </section>
      </main>
    </section>
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { Close, SwitchButton, Upload, UploadFilled, VideoPlay } from '@element-plus/icons-vue'
import {
  cancelRS232DirectUpgrade,
  getRS232RelayStatus,
  saveRS232DirectUpgradeBin,
  startRS232Relay,
  stopRS232Relay
} from '@/api/rs232'

defineOptions({
  name: 'FirmwareUpgrade'
})

const form = reactive({
  deviceListen: ':4001'
})

const upgradeForm = reactive({
  address: 0
})

const status = ref({
  running: false,
  bytes: {},
  frames: [],
  upgrade: {}
})

const uploadRef = ref()
const selectedFile = ref(null)
let timer = 0

const upgrade = computed(() => status.value.upgrade || {})
const savedBin = computed(() => status.value.savedBin || {})

const refreshStatus = async () => {
  const res = await getRS232RelayStatus()
  status.value = res.data || status.value
  if (status.value.deviceListen) form.deviceListen = status.value.deviceListen
}

const startRelay = async () => {
  const res = await startRS232Relay({ ...form })
  status.value = res.data || status.value
  ElMessage.success('RS232 监听已启动')
}

const stopRelay = async () => {
  const res = await stopRS232Relay()
  status.value = res.data || status.value
  ElMessage.success('RS232 监听已停止')
}

const handleFileChange = (file) => {
  selectedFile.value = file.raw
}

const handleFileRemove = () => {
  selectedFile.value = null
}

const handleFileExceed = (files) => {
  uploadRef.value?.clearFiles()
  const file = files[0]
  uploadRef.value?.handleStart(file)
  selectedFile.value = file
}

const saveUpgradeBin = async () => {
  if (!selectedFile.value) {
    ElMessage.warning('请选择 .bin 升级文件')
    return
  }
  const res = await saveRS232DirectUpgradeBin(selectedFile.value, {
    address: upgradeForm.address
  })
  status.value = res.data || status.value
  ElMessage.success('升级包已保存，按设备 KEY0 后自动升级')
}

const cancelDirectUpgrade = async () => {
  const res = await cancelRS232DirectUpgrade()
  status.value = res.data || status.value
  ElMessage.success('直接升级已取消')
}

const byteCount = (direction) => formatBytes(status.value.bytes?.[direction] || 0)

const formatBytes = (value) => {
  if (value > 1024 * 1024) return `${(value / 1024 / 1024).toFixed(2)} MB`
  if (value > 1024) return `${(value / 1024).toFixed(1)} KB`
  return `${value} B`
}

const endpointText = (endpoint) => {
  if (!endpoint?.connected) return '未连接'
  return endpoint.remote || '已连接'
}

const directionText = (direction) => {
  const labels = {
    device_key0: '设备 KEY0',
    server_to_device: '服务器 -> 设备',
    device_to_server: '设备 -> 服务器'
  }
  return labels[direction] || direction || '未知'
}

const stageText = (stage) => {
  const labels = {
    starting: '准备',
    send_jump_prelude: '发送跳转帧',
    send_ff_prelude: '发送 FF 前导',
    request_mcu_upgrade: '请求 MCU 升级',
    send_file_info: '发送文件信息',
    send_data: '发送固件数据',
    finish: '结束升级',
    completed: '完成',
    failed: '失败',
    cancelled: '取消',
    '': '待命'
  }
  return labels[stage] || stage || '待命'
}

const spacedHex = (hex = '') => hex.match(/.{1,2}/g)?.join(' ') || ''

const formatTime = (value) => {
  if (!value) return ''
  return new Date(value).toLocaleTimeString()
}

onMounted(async () => {
  await refreshStatus()
  timer = window.setInterval(refreshStatus, 1500)
})

onBeforeUnmount(() => {
  window.clearInterval(timer)
})
</script>

<style scoped>
.rs232-monitor {
  min-height: calc(100vh - 120px);
  color: #17202a;
}

.workspace {
  display: grid;
  grid-template-columns: 340px minmax(0, 1fr);
  gap: 18px;
  min-height: calc(100vh - 140px);
}

.rail {
  display: flex;
  flex-direction: column;
  gap: 22px;
  padding: 24px;
  background: #101820;
  color: #f5f7fb;
  border-radius: 8px;
}

.eyebrow {
  margin: 0 0 8px;
  color: #8fd7c7;
  font-size: 12px;
  letter-spacing: 0;
  text-transform: uppercase;
}

h1,
h2,
p {
  margin: 0;
}

h1 {
  font-size: 28px;
  line-height: 1.15;
  font-weight: 720;
}

h2 {
  font-size: 16px;
  font-weight: 700;
}

.relay-state {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  width: fit-content;
  color: #b8c4cf;
}

.relay-state span {
  width: 10px;
  height: 10px;
  border-radius: 999px;
  background: #79838d;
}

.relay-state.online span {
  background: #42d392;
  box-shadow: 0 0 0 5px rgba(66, 211, 146, 0.15);
}

.relay-form :deep(.el-form-item__label) {
  color: #b8c4cf;
}

.upgrade-options :deep(.el-form-item) {
  margin-bottom: 0;
}

.upgrade-options :deep(.el-form-item__label) {
  color: #b8c4cf;
}

.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
}

.direct-upgrade {
  display: grid;
  gap: 14px;
}

.direct-upgrade header,
.frames header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.direct-upgrade :deep(.el-upload-dragger) {
  padding: 20px 14px;
  background: rgba(255, 255, 255, 0.06);
  border-color: rgba(255, 255, 255, 0.28);
}

.upload-icon {
  color: #8fd7c7;
  font-size: 28px;
}

.upload-text {
  color: #dce6ef;
  font-size: 13px;
}

.upgrade-facts,
.endpoint-list {
  display: grid;
  gap: 12px;
  margin: 0;
}

.endpoint-list {
  margin-top: auto;
}

.upgrade-facts div,
.endpoint-list div {
  display: flex;
  justify-content: space-between;
  gap: 12px;
}

.upgrade-facts dt,
.endpoint-list dt {
  color: #8b98a5;
}

.upgrade-facts dd,
.endpoint-list dd {
  min-width: 0;
  margin: 0;
  overflow-wrap: anywhere;
  text-align: right;
}

.main {
  display: flex;
  flex-direction: column;
  gap: 18px;
  min-width: 0;
}

.metrics {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
}

.metric,
.frames {
  background: #fff;
  border: 1px solid #e5e9f0;
  border-radius: 8px;
}

.metric {
  min-height: 86px;
  padding: 18px;
}

.metric span {
  display: block;
  color: #66717d;
  font-size: 13px;
}

.metric strong {
  display: block;
  margin-top: 8px;
  overflow-wrap: anywhere;
  font-size: 22px;
}

.frames {
  padding: 18px;
}

.frames header {
  margin-bottom: 14px;
}

.frame-list {
  display: grid;
  align-content: start;
  gap: 10px;
  max-height: 580px;
  overflow: auto;
}

.frame-row {
  display: grid;
  gap: 8px;
  padding: 12px;
  border: 1px solid #e8edf2;
  border-radius: 8px;
  background: #fbfcfe;
}

.frame-meta {
  display: flex;
  align-items: center;
  gap: 10px;
  color: #6c7783;
  font-size: 12px;
}

.frame-meta b {
  color: #1c6dd0;
}

.frame-meta b.device_key0,
.frame-meta b.device_to_server {
  color: #16835f;
}

.frame-meta b.server_to_device {
  color: #b26b00;
}

code {
  white-space: normal;
  overflow-wrap: anywhere;
  color: #26313d;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 12px;
  line-height: 1.7;
}

@media (max-width: 1180px) {
  .workspace,
  .metrics {
    grid-template-columns: 1fr;
  }

  .rail {
    min-height: auto;
  }
}
</style>
