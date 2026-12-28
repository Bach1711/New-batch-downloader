import { useState, useEffect, useRef, useMemo } from 'react'
import * as VideoEditorAPI from '../../wailsjs/go/main/VideoEditor'
import { main } from '../../wailsjs/go/models'
import { EventsOn } from '../../wailsjs/runtime/runtime'
import { BatchFolderModal } from './BatchFolderModal'
import {
  ChannelStatus,
  EditorChannelDoneEvent,
  EditorLogEntry,
  EditorLogEvent,
  EditorProgressEvent,
  EditorQueueDoneEvent,
  ExternalChannelImport,
  FilterMode,
  MergeChannelItem,
  MergeSettings,
} from './types'

interface ShortsMergerTabProps {
  onRunningChange?: (running: boolean) => void
  onSpeedChange?: (speed: number) => void
  incomingImport?: ExternalChannelImport | null
  onIncomingImported?: (addedCount: number) => void
}

const SPEED_PRESETS = [1.0, 1.1, 1.15, 1.2, 1.25]
const CONCURRENCY_OPTIONS = [1, 2, 3, 4]

const FILTER_OPTIONS: Array<{ val: FilterMode; label: string; buttonLabel: string }> = [
  { val: 'all', label: 'Tất cả', buttonLabel: 'Trạng thái: Tất cả' },
  { val: 'queued', label: 'Chờ chạy / Đang chạy', buttonLabel: 'Trạng thái: Chờ / Đang chạy' },
  { val: 'done', label: 'Hoàn thành', buttonLabel: 'Trạng thái: Hoàn thành' },
  { val: 'empty', label: 'Chưa có video (Trống)', buttonLabel: 'Trạng thái: Trống' },
]

function formatTimeNow(): string {
  return new Date().toTimeString().slice(0, 8)
}

function formatEta(etaSec: number): string {
  if (!etaSec || etaSec <= 0) return ''
  if (etaSec < 60) return `~${etaSec} giây`
  const mins = Math.max(1, Math.round(etaSec / 60))
  return `~${mins} phút`
}

export function ShortsMergerTab({
  onRunningChange,
  onSpeedChange,
  incomingImport,
  onIncomingImported,
}: ShortsMergerTabProps) {
  const [channels, setChannels] = useState<MergeChannelItem[]>([])
  const [filterMode, setFilterMode] = useState<FilterMode>('all')
  const [filterMenuOpen, setFilterMenuOpen] = useState(false)
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [batchModalOpen, setBatchModalOpen] = useState(false)
  const [isScanning, setIsScanning] = useState(false)
  const [isRunning, setIsRunning] = useState(false)
  const [stopRequested, setStopRequested] = useState(false)
  const [liveStatusText, setLiveStatusText] = useState('Sẵn sàng')
  const [logOpen, setLogOpen] = useState(false)
  const [logs, setLogs] = useState<EditorLogEntry[]>([])
  const [toastMsg, setToastMsg] = useState('')
  const [toastVisible, setToastVisible] = useState(false)
  const [speedText, setSpeedText] = useState('1.1')

  const [settings, setSettings] = useState<MergeSettings>({
    speed: 1.1,
    minClips: 5,
    minDurationSec: 60,
    resolution: '1080x1920',
    mergeRemainder: true,
    concurrency: 1,
  })

  const channelsRef = useRef<MergeChannelItem[]>([])
  const lastHandledImportKeyRef = useRef<number>(0)
  const nextLogIdRef = useRef(1)
  const nextChannelIdRef = useRef(1)
  const toastTimerRef = useRef<number | null>(null)
  const logDrawerRef = useRef<HTMLDivElement>(null)
  const filterWrapRef = useRef<HTMLDivElement>(null)
  const settingsWrapRef = useRef<HTMLDivElement>(null)

  const showToast = (msg: string) => {
    setToastMsg(msg)
    setToastVisible(true)
    if (toastTimerRef.current) {
      window.clearTimeout(toastTimerRef.current)
    }
    toastTimerRef.current = window.setTimeout(() => {
      setToastVisible(false)
    }, 2800)
  }

  const appendLog = (level: EditorLogEntry['level'], message: string, timeStr?: string) => {
    setLogs((prev) => {
      const next = [
        ...prev,
        {
          id: nextLogIdRef.current++,
          time: timeStr || formatTimeNow(),
          level,
          message,
        },
      ]
      return next.length > 400 ? next.slice(next.length - 400) : next
    })
  }

  // Sync channelsRef for external imports
  useEffect(() => {
    channelsRef.current = channels
  }, [channels])

  // Handle external channels sent from Tab Tải Video
  useEffect(() => {
    if (!incomingImport || incomingImport.key === lastHandledImportKeyRef.current) return
    lastHandledImportKeyRef.current = incomingImport.key
    if (!incomingImport.pairs || incomingImport.pairs.length === 0) return

    let cancelled = false
    const importPairs = async () => {
      const existingSrcSet = new Set(channelsRef.current.map((c) => c.srcDir.toLowerCase()))
      const newItems: MergeChannelItem[] = []
      let added = 0

      for (const pair of incomingImport.pairs) {
        const key = pair.srcDir.toLowerCase()
        if (existingSrcSet.has(key)) continue
        try {
          const scanned = await VideoEditorAPI.ScanChannelFolder(
            pair.srcDir,
            pair.outDir,
            settings.minClips
          )
          if (cancelled) return
          existingSrcSet.add(key)
          const status =
            (scanned.status as ChannelStatus) || (scanned.totalClips > 0 ? 'queued' : 'empty')
          newItems.push({
            id: `ch-${Date.now()}-${nextChannelIdRef.current++}`,
            name: scanned.name,
            srcDir: scanned.srcDir,
            outDir: scanned.outDir,
            totalClips: scanned.totalClips,
            usedClips: scanned.usedClips,
            remainingClips: scanned.remainingClips,
            doneOutputs: scanned.doneOutputs,
            estOutputs: scanned.estOutputs,
            selected: status === 'queued',
            status,
            errorCount: 0,
            etaSec: 0,
            avgSecPerVideo: 0,
          })
          added++
        } catch (err: any) {
          appendLog('error', `Không quét được thư mục từ Tab Tải Video (${pair.srcDir}): ${err?.message || err}`)
        }
      }

      if (!cancelled) {
        if (newItems.length > 0) {
          setChannels((prev) => [...prev, ...newItems])
          appendLog('info', `Đã nhận ${newItems.length} kênh từ Tab Tải Video vào bảng Ghép Shorts.`)
        }
        onIncomingImported?.(added)
      }
    }

    importPairs()
    return () => {
      cancelled = true
    }
  }, [incomingImport, settings.minClips, onIncomingImported])

  // Sync running indicator & speed with parent shell
  useEffect(() => {
    onRunningChange?.(isRunning)
  }, [isRunning, onRunningChange])

  useEffect(() => {
    onSpeedChange?.(settings.speed)
  }, [settings.speed, onSpeedChange])

  // Auto scroll log drawer
  useEffect(() => {
    if (logOpen && logDrawerRef.current) {
      logDrawerRef.current.scrollTop = logDrawerRef.current.scrollHeight
    }
  }, [logs, logOpen])

  // Close popovers on outside click
  useEffect(() => {
    const handleDocClick = (e: MouseEvent) => {
      const target = e.target as Node
      if (filterWrapRef.current && !filterWrapRef.current.contains(target)) {
        setFilterMenuOpen(false)
      }
      if (settingsWrapRef.current && !settingsWrapRef.current.contains(target)) {
        setSettingsOpen(false)
      }
    }
    document.addEventListener('mousedown', handleDocClick)
    return () => document.removeEventListener('mousedown', handleDocClick)
  }, [])

  // Query FFmpeg / GPU info on mount
  useEffect(() => {
    let mounted = true
    VideoEditorAPI.GetSystemInfo()
      .then((info) => {
        if (!mounted) return
        if (info.ready) {
          appendLog('info', `[Hệ thống] Sẵn sàng • FFmpeg + ${info.encoderName}`)
        } else {
          appendLog('warn', `[Hệ thống] Chưa tìm thấy ffmpeg.exe: ${info.error || 'Vui lòng đặt ffmpeg.exe cạnh tool'}`)
        }
      })
      .catch(() => {})

    return () => {
      mounted = false
    }
  }, [])

  // Subscribe to Wails backend realtime events
  useEffect(() => {
    const offLog = EventsOn('editor:log', (data: EditorLogEvent) => {
      if (!data) return
      appendLog(data.level || 'info', data.message || '', data.time)
    })

    const offProgress = EventsOn('editor:progress', (data: EditorProgressEvent) => {
      if (!data) return
      setChannels((prev) =>
        prev.map((ch) => {
          if (ch.id !== data.channelId) return ch
          const remaining = Math.max(0, (data.totalClips ?? ch.totalClips) - (data.usedClips ?? ch.usedClips))
          return {
            ...ch,
            status: 'running',
            doneOutputs: data.doneOutputs ?? ch.doneOutputs,
            estOutputs: data.estOutputs ?? ch.estOutputs,
            usedClips: data.usedClips ?? ch.usedClips,
            totalClips: data.totalClips ?? ch.totalClips,
            remainingClips: remaining,
            errorCount: data.errorCount ?? ch.errorCount,
            etaSec: data.etaSec ?? 0,
            avgSecPerVideo: data.avgSecPerVideo ?? ch.avgSecPerVideo,
            currentFile: data.currentFile,
          }
        })
      )
      const speedNote = data.avgSecPerVideo > 0 ? ` (~${data.avgSecPerVideo}s/video)` : ''
      setLiveStatusText(`Đang xuất: ${data.channelName} — ${data.currentFile}${speedNote}`)
    })

    const offChannelDone = EventsOn('editor:channel_done', (data: EditorChannelDoneEvent) => {
      if (!data) return
      setChannels((prev) =>
        prev.map((ch) => {
          if (ch.id !== data.channelId) return ch
          const total = data.totalClips ?? ch.totalClips
          const used = data.usedClips ?? ch.usedClips
          const nextStatus: ChannelStatus = data.status || 'done'
          return {
            ...ch,
            status: nextStatus,
            selected: nextStatus === 'done' || nextStatus === 'empty' ? false : ch.selected,
            doneOutputs: data.doneOutputs ?? ch.doneOutputs,
            estOutputs: data.estOutputs ?? ch.estOutputs,
            usedClips: used,
            totalClips: total,
            remainingClips: Math.max(0, total - used),
            errorCount: data.errorCount ?? ch.errorCount,
            etaSec: 0,
            currentFile: undefined,
          }
        })
      )
    })

    const offQueueDone = EventsOn('editor:queue_done', (data: EditorQueueDoneEvent) => {
      setIsRunning(false)
      setStopRequested(false)
      if (data?.stopped) {
        setLiveStatusText('Đã dừng an toàn')
        showToast('Đã dừng an toàn & lưu lịch sử merge_history.json!')
      } else {
        setLiveStatusText('✓ Hoàn thành tất cả')
        showToast(`Hoàn tất! Đã xuất mới ${data?.totalOutputs ?? 0} video ghép.`)
      }
    })

    return () => {
      offLog()
      offProgress()
      offChannelDone()
      offQueueDone()
    }
  }, [])

  const applySpeed = (val: number) => {
    const clamped = Math.min(2.0, Math.max(0.5, Number(val.toFixed(2))))
    setSettings((prev) => ({ ...prev, speed: clamped }))
    setSpeedText(String(clamped))
  }

  const handleSpeedInput = (raw: string) => {
    setSpeedText(raw)
    const parsed = parseFloat(raw)
    if (!isNaN(parsed) && parsed >= 0.5 && parsed <= 2.0) {
      setSettings((prev) => ({ ...prev, speed: parsed }))
    }
  }

  const handleMinClipsChange = (raw: string) => {
    const parsed = parseInt(raw, 10)
    if (isNaN(parsed)) return
    const nextMin = Math.min(20, Math.max(2, parsed))
    setSettings((prev) => ({ ...prev, minClips: nextMin }))
    setChannels((prev) =>
      prev.map((ch) => {
        if (ch.status !== 'queued') return ch
        const estRem = ch.remainingClips >= nextMin ? Math.floor(ch.remainingClips / nextMin) : ch.remainingClips > 0 ? 1 : 0
        return { ...ch, estOutputs: ch.doneOutputs + estRem }
      })
    )
  }

  const handleConfirmBatchFolders = async (pairs: Array<{ srcDir: string; outDir: string }>) => {
    setIsScanning(true)
    let added = 0
    let skipped = 0
    const newItems: MergeChannelItem[] = []

    try {
      const existingSrcSet = new Set(channels.map((c) => c.srcDir.toLowerCase()))

      for (const pair of pairs) {
        const key = pair.srcDir.toLowerCase()
        if (existingSrcSet.has(key)) {
          skipped++
          continue
        }
        try {
          const scanned = await VideoEditorAPI.ScanChannelFolder(
            pair.srcDir,
            pair.outDir,
            settings.minClips
          )
          existingSrcSet.add(key)
          const status = (scanned.status as ChannelStatus) || (scanned.totalClips > 0 ? 'queued' : 'empty')
          newItems.push({
            id: `ch-${Date.now()}-${nextChannelIdRef.current++}`,
            name: scanned.name,
            srcDir: scanned.srcDir,
            outDir: scanned.outDir,
            totalClips: scanned.totalClips,
            usedClips: scanned.usedClips,
            remainingClips: scanned.remainingClips,
            doneOutputs: scanned.doneOutputs,
            estOutputs: scanned.estOutputs,
            selected: status === 'queued',
            status,
            errorCount: 0,
            etaSec: 0,
            avgSecPerVideo: 0,
          })
          added++
        } catch (err: any) {
          appendLog('error', `Không quét được thư mục ${pair.srcDir}: ${err?.message || err}`)
        }
      }

      if (newItems.length > 0) {
        setChannels((prev) => [...prev, ...newItems])
      }
      setBatchModalOpen(false)
      if (added > 0 && skipped > 0) {
        showToast(`Đã quét & thêm ${added} kênh (bỏ qua ${skipped} kênh trùng).`)
      } else if (added > 0) {
        showToast(`Đã quét & thêm ${added} kênh vào bảng!`)
      } else if (skipped > 0) {
        showToast('Các thư mục đã chọn đều đã có trong danh sách.')
      } else {
        showToast('Không thể quét thư mục nào — xem log để biết chi tiết.')
      }
    } finally {
      setIsScanning(false)
    }
  }

  const handleChangeChannelSource = async (channelId: string) => {
    if (isRunning) return
    const current = channels.find((c) => c.id === channelId)
    if (!current) return

    try {
      const newSrc = await VideoEditorAPI.SelectFolder(`Đổi thư mục nguồn cho kênh "${current.name}"`)
      if (!newSrc) return

      const scanned = await VideoEditorAPI.ScanChannelFolder(
        newSrc,
        current.outDir,
        settings.minClips
      )
      const status = (scanned.status as ChannelStatus) || (scanned.totalClips > 0 ? 'queued' : 'empty')

      setChannels((prev) =>
        prev.map((ch) =>
          ch.id === channelId
            ? {
                ...ch,
                name: scanned.name,
                srcDir: scanned.srcDir,
                outDir: scanned.outDir,
                totalClips: scanned.totalClips,
                usedClips: scanned.usedClips,
                remainingClips: scanned.remainingClips,
                doneOutputs: scanned.doneOutputs,
                estOutputs: scanned.estOutputs,
                status,
                selected: status === 'queued',
                errorCount: 0,
                etaSec: 0,
              }
            : ch
        )
      )
      showToast(`Đã đổi nguồn kênh thành "${scanned.name}" (${scanned.totalClips} clip gốc)`)
    } catch (err: any) {
      showToast(`Lỗi đổi thư mục nguồn: ${err?.message || err}`)
    }
  }

  const handleOpenOutFolder = async (outDir: string) => {
    try {
      await VideoEditorAPI.OpenFolderInExplorer(outDir)
    } catch (err: any) {
      showToast(`Không mở được thư mục: ${err?.message || err}`)
    }
  }

  // Bulk actions
  const handleSelectAll = () => {
    if (isRunning) return
    setChannels((prev) =>
      prev.map((c) => (c.status !== 'empty' && c.status !== 'done' ? { ...c, selected: true } : c))
    )
  }

  const handleUnselectAll = () => {
    if (isRunning) return
    setChannels((prev) => prev.map((c) => ({ ...c, selected: false })))
  }

  const handleDeleteSelected = () => {
    if (isRunning) return
    const count = channels.filter((c) => c.selected).length
    if (count === 0) return
    setChannels((prev) => prev.filter((c) => !c.selected))
    showToast(`Đã xóa ${count} kênh đang chọn khỏi danh sách`)
  }

  const handleClearQueued = () => {
    if (isRunning) return
    setChannels((prev) => prev.filter((c) => c.status !== 'queued'))
  }

  const handleClearDone = () => {
    if (isRunning) return
    setChannels((prev) => prev.filter((c) => c.status !== 'done'))
  }

  const handleClearAll = () => {
    if (isRunning) return
    setChannels([])
    setLiveStatusText('Sẵn sàng')
  }

  const handleToggleSelect = (id: string) => {
    if (isRunning) return
    setChannels((prev) => prev.map((c) => (c.id === id ? { ...c, selected: !c.selected } : c)))
  }

  const handleRemoveChannel = (id: string) => {
    if (isRunning) return
    setChannels((prev) => prev.filter((c) => c.id !== id))
  }

  // Start / Stop
  const handleStartRun = async () => {
    if (isRunning) return
    const targetChannels = channels.filter(
      (c) => c.selected && c.status !== 'done' && c.status !== 'empty'
    )
    if (targetChannels.length === 0) {
      showToast('Hãy tick chọn ít nhất 1 kênh còn clip để ghép.')
      return
    }

    const tasks = targetChannels.map(
      (c) =>
        new main.ShortsChannelTask({
          id: c.id,
          name: c.name,
          srcDir: c.srcDir,
          outDir: c.outDir,
        })
    )
    const cfg = new main.ShortsMergeSettings({
      speed: settings.speed,
      minClips: settings.minClips,
      minDurationSec: settings.minDurationSec,
      resolution: settings.resolution,
      mergeRemainder: settings.mergeRemainder,
      concurrency: settings.concurrency,
    })

    try {
      setIsRunning(true)
      setStopRequested(false)
      setLiveStatusText(
        `Đang khởi động hàng đợi (${tasks.length} kênh • ${Math.min(settings.concurrency, tasks.length)} luồng)...`
      )
      await VideoEditorAPI.StartMergeQueue(tasks, cfg)
    } catch (err: any) {
      setIsRunning(false)
      setStopRequested(false)
      setLiveStatusText('Lỗi khởi động')
      showToast(`Không thể bắt đầu ghép: ${err?.message || err}`)
      appendLog('error', `Không thể bắt đầu ghép: ${err?.message || err}`)
    }
  }

  const handleRequestStop = async () => {
    if (!isRunning || stopRequested) return
    setStopRequested(true)
    setLiveStatusText('Đang hoàn tất video hiện tại để dừng an toàn...')
    try {
      await VideoEditorAPI.StopMergeQueue()
    } catch (err: any) {
      showToast(`Lỗi gửi lệnh dừng: ${err?.message || err}`)
    }
  }

  // Derived stats
  const visibleChannels = useMemo(() => {
    return channels.filter((c) => {
      if (filterMode === 'queued') return c.status === 'queued' || c.status === 'running'
      if (filterMode === 'done') return c.status === 'done'
      if (filterMode === 'empty') return c.status === 'empty'
      return true
    })
  }, [channels, filterMode])

  const queuedCount = channels.filter((c) => c.status === 'queued').length
  const runningChannels = channels.filter((c) => c.status === 'running')
  const doneCount = channels.filter((c) => c.status === 'done').length
  const totalErrors = channels.reduce((sum, c) => sum + (c.errorCount || 0), 0)
  const selectedCount = channels.filter((c) => c.selected).length
  const selectedPending = channels.filter(
    (c) => c.selected && c.status !== 'done' && c.status !== 'empty'
  )
  const anyChecked = selectedCount > 0
  const totalEstRemaining = selectedPending.reduce(
    (sum, c) => sum + Math.max(0, c.estOutputs - c.doneOutputs),
    0
  )

  const computedLiveStatus = useMemo(() => {
    if (isRunning && !stopRequested && runningChannels.length > 1) {
      const parts = runningChannels.map(
        (ch) => `${ch.name}${ch.currentFile ? ` (${ch.currentFile})` : ''}`
      )
      return `Đang chạy ${runningChannels.length} luồng: ${parts.join(' | ')}`
    }
    return liveStatusText
  }, [isRunning, stopRequested, runningChannels, liveStatusText])

  const activeFilterOption =
    FILTER_OPTIONS.find((opt) => opt.val === filterMode) || FILTER_OPTIONS[0]

  return (
    <div className="min-h-screen bg-gradient-to-br from-slate-900 via-slate-800 to-slate-900 text-white pb-10">
      <div className="max-w-6xl mx-auto p-6 space-y-4">
        {/* Header */}
        <div className="text-center py-2">
          <h1 className="text-3xl font-bold bg-gradient-to-r from-cyan-400 via-blue-500 to-purple-500 bg-clip-text text-transparent">
            Ghép Shorts (Speed {settings.speed}x)
          </h1>
          <p className="text-slate-400 text-sm mt-1.5">
            Chọn hàng loạt thư mục kênh &amp; thư mục xuất → bấm Chạy là tự động ghép một lèo đến khi xong
          </p>
        </div>

        {/* CARD 1: Single Folder Picker + Settings Gear */}
        <div className="bg-slate-800/60 border border-slate-700/70 rounded-xl p-4 flex items-center justify-between gap-3 relative">
          <div className="flex items-center gap-3 flex-1 min-w-0">
            <button
              type="button"
              disabled={isRunning}
              onClick={() => setBatchModalOpen(true)}
              className="h-11 px-5 rounded-xl bg-cyan-600 hover:bg-cyan-500 text-white text-sm font-semibold inline-flex items-center gap-2 shrink-0 shadow-lg shadow-cyan-900/30 transition-colors disabled:opacity-45 disabled:cursor-not-allowed"
            >
              <span>📂</span>
              <span>Chọn thư mục kênh</span>
            </button>
            <span className="text-xs text-slate-400 truncate">
              Mở bảng chọn nhiều thư mục kênh (mỗi dòng chọn nguồn lấy video → chọn nơi xuất)
            </span>
          </div>

          <div ref={settingsWrapRef} className="relative shrink-0">
            <button
              type="button"
              onClick={() => setSettingsOpen((prev) => !prev)}
              title="Cài đặt thông số ghép"
              className={`h-11 w-11 rounded-xl border text-lg inline-flex items-center justify-center transition-colors ${
                settingsOpen
                  ? 'border-blue-500/60 bg-slate-700 text-white'
                  : 'border-slate-700 bg-slate-900/70 text-slate-300 hover:text-white hover:border-slate-500'
              }`}
            >
              ⚙
            </button>

            {/* Settings Popover */}
            {settingsOpen && (
              <div className="absolute right-0 top-14 w-80 bg-slate-900 border border-slate-700 rounded-xl p-4 shadow-2xl z-40 space-y-3">
                <div className="flex items-center justify-between border-b border-slate-800 pb-2.5">
                  <span className="text-sm font-semibold text-slate-100">
                    Cài đặt Ghép Shorts {settings.speed}x
                  </span>
                  <button
                    type="button"
                    onClick={() => setSettingsOpen(false)}
                    className="text-xs text-slate-400 hover:text-white"
                  >
                    Đóng ✕
                  </button>
                </div>

                <div className="flex items-center justify-between text-xs text-slate-300">
                  <label htmlFor="sm-min-clips">Số clip tối thiểu / video</label>
                  <input
                    id="sm-min-clips"
                    type="number"
                    min={2}
                    max={20}
                    disabled={isRunning}
                    value={settings.minClips}
                    onChange={(e) => handleMinClipsChange(e.target.value)}
                    className="w-24 bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-1.5 text-right text-slate-100 focus:outline-none focus:border-cyan-500 disabled:opacity-50"
                  />
                </div>

                <div className="flex items-center justify-between text-xs text-slate-300">
                  <label htmlFor="sm-min-dur">Thời lượng tối thiểu (giây)</label>
                  <input
                    id="sm-min-dur"
                    type="number"
                    min={15}
                    max={600}
                    disabled={isRunning}
                    value={settings.minDurationSec}
                    onChange={(e) => {
                      const v = parseInt(e.target.value, 10)
                      if (!isNaN(v)) {
                        setSettings((prev) => ({
                          ...prev,
                          minDurationSec: Math.min(600, Math.max(15, v)),
                        }))
                      }
                    }}
                    className="w-24 bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-1.5 text-right text-slate-100 focus:outline-none focus:border-cyan-500 disabled:opacity-50"
                  />
                </div>

                <div className="space-y-1.5 text-xs text-slate-300">
                  <div className="flex items-center justify-between">
                    <label htmlFor="sm-speed">Tốc độ (Speed — mặc định 1.1x)</label>
                    <input
                      id="sm-speed"
                      type="number"
                      step={0.05}
                      min={0.5}
                      max={2.0}
                      disabled={isRunning}
                      value={speedText}
                      onChange={(e) => handleSpeedInput(e.target.value)}
                      onBlur={() => setSpeedText(String(settings.speed))}
                      className="w-24 bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-1.5 text-right text-slate-100 focus:outline-none focus:border-cyan-500 disabled:opacity-50"
                    />
                  </div>
                  <div className="flex items-center justify-end gap-1.5">
                    {SPEED_PRESETS.map((preset) => {
                      const active = Math.abs(settings.speed - preset) < 0.001
                      return (
                        <button
                          key={preset}
                          type="button"
                          disabled={isRunning}
                          onClick={() => {
                            applySpeed(preset)
                            showToast(`Đã đặt tốc độ ghép: ${preset}x`)
                          }}
                          className={`px-2 py-1 rounded-md text-[11px] font-semibold border transition-colors disabled:opacity-45 ${
                            active
                              ? 'bg-blue-600 border-blue-500 text-white'
                              : 'bg-slate-950 border-slate-700 text-slate-400 hover:text-white hover:border-slate-500'
                          }`}
                        >
                          {preset.toFixed(preset % 0.1 === 0 ? 1 : 2)}x
                        </button>
                      )
                    })}
                  </div>
                </div>

                <div className="space-y-1.5 text-xs text-slate-300">
                  <div className="flex items-center justify-between">
                    <label>Số kênh chạy song song</label>
                    <span className="text-[11px] text-cyan-300 font-semibold">
                      {settings.concurrency} luồng
                    </span>
                  </div>
                  <div className="grid grid-cols-4 gap-1.5">
                    {CONCURRENCY_OPTIONS.map((n) => {
                      const active = settings.concurrency === n
                      return (
                        <button
                          key={n}
                          type="button"
                          disabled={isRunning}
                          onClick={() => {
                            setSettings((prev) => ({ ...prev, concurrency: n }))
                            showToast(`Đã đặt chạy song song: ${n} luồng`)
                          }}
                          className={`py-1.5 rounded-md text-[11px] font-semibold border transition-colors disabled:opacity-45 ${
                            active
                              ? 'bg-blue-600 border-blue-500 text-white'
                              : 'bg-slate-950 border-slate-700 text-slate-400 hover:text-white hover:border-slate-500'
                          }`}
                        >
                          {n} luồng
                        </button>
                      )
                    })}
                  </div>
                  <p className="text-[10.5px] text-slate-400 leading-snug">
                    {settings.concurrency === 1
                      ? '1 luồng: ổn định nhất khi treo máy nhiều giờ.'
                      : settings.concurrency === 2
                      ? '2 luồng (Khuyên dùng): cân bằng tốt giữa tốc độ và GPU.'
                      : '3–4 luồng: chỉ nên bật khi GPU khỏe + RAM ≥ 16GB; quá tải dễ chậm hơn.'}
                  </p>
                </div>

                <div className="flex items-center justify-between text-xs text-slate-300">
                  <label htmlFor="sm-res">Khung hình đầu ra</label>
                  <select
                    id="sm-res"
                    disabled={isRunning}
                    value={settings.resolution}
                    onChange={(e) =>
                      setSettings((prev) => ({
                        ...prev,
                        resolution: e.target.value as '1080x1920' | '1920x1080',
                      }))
                    }
                    className="w-36 bg-slate-950 border border-slate-700 rounded-lg px-2 py-1.5 text-slate-100 focus:outline-none focus:border-cyan-500 disabled:opacity-50"
                  >
                    <option value="1080x1920">1080×1920 (9:16)</option>
                    <option value="1920x1080">1920×1080 (16:9)</option>
                  </select>
                </div>

                <div className="flex items-center justify-between text-xs text-slate-300">
                  <label htmlFor="sm-rem">
                    Ghép nốt clip dư (nếu ≥ {settings.minDurationSec}s)
                  </label>
                  <input
                    id="sm-rem"
                    type="checkbox"
                    disabled={isRunning}
                    checked={settings.mergeRemainder}
                    onChange={(e) =>
                      setSettings((prev) => ({ ...prev, mergeRemainder: e.target.checked }))
                    }
                    className="w-4 h-4 accent-blue-600 cursor-pointer"
                  />
                </div>

                <p className="text-[11px] text-slate-400 border-t border-slate-800 pt-2.5 leading-relaxed">
                  Tự phát hiện GPU (AMD/NVIDIA/Intel) &amp; tự chuyển CPU nếu treo quá 150s. Tự lưu{' '}
                  <code className="text-cyan-300">merge_history.json</code> chống trùng clip.
                </p>
              </div>
            )}
          </div>
        </div>

        {/* QUICK ACTION BUTTONS ROW */}
        <div className="flex items-center flex-wrap gap-2.5">
          <button
            type="button"
            disabled={isRunning || queuedCount === 0}
            onClick={handleSelectAll}
            className="h-9 px-4 rounded-xl bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold inline-flex items-center gap-1.5 transition-colors disabled:opacity-40 disabled:cursor-not-allowed"
          >
            <span>☑</span>
            <span>Chọn tất cả</span>
          </button>

          <button
            type="button"
            disabled={isRunning || !anyChecked}
            onClick={handleUnselectAll}
            className="h-9 px-4 rounded-xl bg-amber-600 hover:bg-amber-500 text-white text-xs font-semibold inline-flex items-center gap-1.5 transition-colors disabled:opacity-40 disabled:cursor-not-allowed"
          >
            <span>☐</span>
            <span>Bỏ chọn tất cả</span>
          </button>

          <button
            type="button"
            disabled={isRunning || selectedCount === 0}
            onClick={handleDeleteSelected}
            className="h-9 px-4 rounded-xl bg-rose-600/85 hover:bg-rose-500 text-white text-xs font-semibold inline-flex items-center gap-1.5 transition-colors disabled:opacity-40 disabled:cursor-not-allowed"
          >
            <span>🗑</span>
            <span>Xóa chọn ({selectedCount})</span>
          </button>

          <button
            type="button"
            disabled={isRunning || queuedCount === 0}
            onClick={handleClearQueued}
            className="h-9 px-4 rounded-xl bg-slate-700/70 hover:bg-slate-700 border border-slate-600/50 text-slate-200 text-xs font-semibold transition-colors disabled:opacity-40 disabled:cursor-not-allowed"
          >
            Xóa chờ ({queuedCount})
          </button>

          <button
            type="button"
            disabled={isRunning || doneCount === 0}
            onClick={handleClearDone}
            className="h-9 px-4 rounded-xl bg-slate-700/70 hover:bg-slate-700 border border-slate-600/50 text-slate-200 text-xs font-semibold transition-colors disabled:opacity-40 disabled:cursor-not-allowed"
          >
            Xóa xong ({doneCount})
          </button>

          <button
            type="button"
            disabled={isRunning || channels.length === 0}
            onClick={handleClearAll}
            className="h-9 px-4 rounded-xl bg-slate-700/70 hover:bg-slate-700 border border-slate-600/50 text-slate-200 text-xs font-semibold transition-colors disabled:opacity-40 disabled:cursor-not-allowed"
          >
            Xóa tất cả
          </button>
        </div>

        {/* CHANNEL LIST CARD */}
        <div className="bg-slate-800/60 border border-slate-700/70 rounded-xl overflow-visible">
          {/* List Header */}
          <div className="px-4 py-3.5 border-b border-slate-700/70 flex items-center justify-between gap-3 flex-wrap">
            <div className="flex items-center gap-3 flex-wrap">
              <div className="text-sm font-bold text-slate-100 flex items-center gap-2">
                <span>🎬</span>
                <span>Danh sách Kênh ({channels.length})</span>
              </div>

              {/* Real Dropdown Filter */}
              <div ref={filterWrapRef} className="relative">
                <button
                  type="button"
                  onClick={() => setFilterMenuOpen((prev) => !prev)}
                  className="bg-slate-900/75 border border-slate-700 hover:border-slate-500 text-slate-300 hover:text-white text-xs px-3 py-1.5 rounded-lg inline-flex items-center gap-2 transition-colors"
                >
                  <span className="text-emerald-400">●</span>
                  <span>{activeFilterOption.buttonLabel}</span>
                  <span>▾</span>
                </button>

                {filterMenuOpen && (
                  <div className="absolute left-0 top-9 w-52 bg-slate-900 border border-slate-700 rounded-xl p-1.5 shadow-2xl z-30">
                    {FILTER_OPTIONS.map((opt) => {
                      const isSel = opt.val === filterMode
                      return (
                        <button
                          key={opt.val}
                          type="button"
                          onClick={() => {
                            setFilterMode(opt.val)
                            setFilterMenuOpen(false)
                          }}
                          className={`w-full text-left px-2.5 py-2 rounded-lg text-xs flex items-center justify-between transition-colors ${
                            isSel
                              ? 'bg-blue-500/15 text-blue-400 font-semibold'
                              : 'text-slate-300 hover:bg-slate-800 hover:text-white'
                          }`}
                        >
                          <span>{opt.label}</span>
                          <span>{isSel ? '✓' : ''}</span>
                        </button>
                      )
                    })}
                  </div>
                )}
              </div>
            </div>

            <span className="text-xs text-slate-400">
              Đang chọn: <strong className="text-slate-200">{selectedPending.length} kênh</strong> (~
              {totalEstRemaining} video ghép)
            </span>
          </div>

          {/* List Body */}
          <div className="min-h-[280px] max-h-[380px] overflow-y-auto p-3.5 space-y-2.5">
            {visibleChannels.length === 0 ? (
              <div className="h-60 flex flex-col items-center justify-center text-center text-slate-500 gap-2 px-4">
                <div className="text-3xl opacity-60">🎞</div>
                <strong className="text-slate-300 text-sm">
                  {channels.length === 0 ? 'Chưa có kênh nào' : 'Không có kênh nào khớp bộ lọc'}
                </strong>
                <span className="text-xs">
                  {channels.length === 0
                    ? 'Bấm nút "📂 Chọn thư mục kênh" phía trên để thêm hàng loạt kênh vào bảng'
                    : 'Đổi bộ lọc Trạng thái để xem các kênh khác'}
                </span>
              </div>
            ) : (
              visibleChannels.map((ch) => {
                const pct =
                  ch.estOutputs > 0
                    ? Math.min(100, Math.round((ch.doneOutputs / ch.estOutputs) * 100))
                    : ch.status === 'done'
                    ? 100
                    : 0

                const etaText = formatEta(ch.etaSec)
                const progressLabel =
                  ch.status === 'running'
                    ? `${ch.doneOutputs}/${ch.estOutputs} video${etaText ? ` • ${etaText}` : ''}`
                    : ch.status === 'done'
                    ? `${ch.doneOutputs}/${Math.max(ch.doneOutputs, ch.estOutputs)} video (100%)`
                    : `Dự kiến ~${ch.estOutputs} video`

                return (
                  <div
                    key={ch.id}
                    className={`rounded-xl border px-3.5 py-3 space-y-2 transition-colors ${
                      ch.status === 'running'
                        ? 'border-blue-500/60 bg-blue-600/10'
                        : ch.status === 'done'
                        ? 'border-slate-700/60 bg-slate-900/35 opacity-80'
                        : ch.status === 'empty'
                        ? 'border-slate-700/50 bg-slate-900/25 opacity-60'
                        : 'border-slate-700/60 bg-slate-900/45 hover:border-slate-600'
                    }`}
                  >
                    <div className="flex items-center justify-between gap-3">
                      <div className="flex items-center gap-3 min-w-0 flex-1">
                        <input
                          type="checkbox"
                          checked={ch.selected}
                          disabled={ch.status === 'empty' || isRunning}
                          onChange={() => handleToggleSelect(ch.id)}
                          className="w-4 h-4 accent-blue-600 cursor-pointer shrink-0 disabled:cursor-not-allowed"
                        />
                        <div className="min-w-0 flex-1">
                          <div className="text-sm font-semibold text-slate-100 truncate" title={ch.name}>
                            {ch.name}
                          </div>
                          <div className="text-xs text-slate-400 mt-0.5 flex items-center gap-2 flex-wrap">
                            <span>
                              {ch.totalClips} clip gốc (còn {ch.remainingClips})
                            </span>
                            <span>•</span>
                            <span className="text-amber-300/90 truncate max-w-md" title={ch.outDir}>
                              → {ch.outDir}
                            </span>
                          </div>
                        </div>
                      </div>

                      <div className="flex items-center gap-2 shrink-0">
                        {ch.status === 'running' && (
                          <span className="text-[11px] font-semibold px-2.5 py-1 rounded-full bg-blue-500/20 text-blue-400">
                            ● Đang ghép
                          </span>
                        )}
                        {ch.status === 'done' && (
                          <span className="text-[11px] font-semibold px-2.5 py-1 rounded-full bg-emerald-500/20 text-emerald-400">
                            ✓ Hoàn thành
                          </span>
                        )}
                        {ch.status === 'empty' && (
                          <span className="text-[11px] font-semibold px-2.5 py-1 rounded-full bg-slate-700/60 text-slate-400">
                            Trống
                          </span>
                        )}
                        {ch.status === 'queued' && (
                          <span className="text-[11px] font-semibold px-2.5 py-1 rounded-full bg-slate-700/60 text-slate-300">
                            Chờ chạy
                          </span>
                        )}

                        <button
                          type="button"
                          disabled={isRunning}
                          onClick={() => handleChangeChannelSource(ch.id)}
                          title="Đổi thư mục nguồn (mở cửa sổ Windows gốc)"
                          className="px-2.5 py-1 rounded-lg border border-slate-700 bg-slate-800/80 text-slate-300 hover:text-cyan-300 hover:border-cyan-500/50 text-xs transition-colors disabled:opacity-40 disabled:cursor-not-allowed"
                        >
                          🔄 Đổi nguồn
                        </button>

                        <button
                          type="button"
                          onClick={() => handleOpenOutFolder(ch.outDir)}
                          title="Mở thư mục xuất trong Windows Explorer"
                          className="px-2.5 py-1 rounded-lg border border-slate-700 bg-slate-800/80 text-slate-300 hover:text-white hover:border-slate-500 text-xs transition-colors"
                        >
                          📂
                        </button>

                        <button
                          type="button"
                          disabled={isRunning}
                          onClick={() => handleRemoveChannel(ch.id)}
                          title="Gỡ kênh khỏi danh sách"
                          className="px-2.5 py-1 rounded-lg border border-slate-700 bg-slate-800/80 text-slate-300 hover:text-red-400 hover:border-red-500/50 text-xs transition-colors disabled:opacity-40 disabled:cursor-not-allowed"
                        >
                          ✕
                        </button>
                      </div>
                    </div>

                    {ch.status !== 'empty' && (
                      <div className="flex items-center gap-3">
                        <div className="flex-1 h-1.5 bg-slate-950/90 rounded-full overflow-hidden">
                          <div
                            className={`h-full rounded-full transition-all duration-300 ${
                              ch.status === 'done'
                                ? 'bg-gradient-to-r from-emerald-600 to-emerald-400'
                                : 'bg-gradient-to-r from-blue-600 to-cyan-400'
                            }`}
                            style={{ width: `${pct}%` }}
                          />
                        </div>
                        <span className="text-xs text-slate-400 min-w-[155px] text-right tabular-nums">
                          {progressLabel}
                        </span>
                      </div>
                    )}
                  </div>
                )
              })
            )}
          </div>

          {/* List Footer */}
          <div className="px-4 py-3 border-t border-slate-700/70 bg-slate-900/40 flex items-center justify-between gap-3 flex-wrap text-xs text-slate-400 rounded-b-xl">
            <span>
              {channels.length} kênh | {doneCount} hoàn thành | {totalErrors} lỗi
            </span>
            <div className="flex items-center gap-4 min-w-0">
              <span className="text-slate-300 truncate max-w-md" title={computedLiveStatus}>
                {computedLiveStatus}
              </span>
              <button
                type="button"
                onClick={() => setLogOpen((prev) => !prev)}
                className="text-slate-300 hover:text-white hover:underline shrink-0"
              >
                {logOpen ? 'Thu gọn log ▴' : 'Xem log ▾'}
              </button>
            </div>
          </div>

          {/* Collapsible Log Drawer */}
          {logOpen && (
            <div
              ref={logDrawerRef}
              className="max-h-40 overflow-y-auto bg-slate-950 border-t border-slate-800 px-4 py-2.5 font-mono text-[11.5px] leading-relaxed rounded-b-xl space-y-0.5"
            >
              {logs.length === 0 ? (
                <div className="text-slate-500">Chưa có log nào.</div>
              ) : (
                logs.map((entry) => (
                  <div
                    key={entry.id}
                    className={
                      entry.level === 'ok'
                        ? 'text-emerald-400'
                        : entry.level === 'warn'
                        ? 'text-amber-400'
                        : entry.level === 'error'
                        ? 'text-red-400'
                        : 'text-sky-400'
                    }
                  >
                    [{entry.time}] {entry.message}
                  </div>
                ))
              )}
            </div>
          )}
        </div>

        {/* BOTTOM PRIMARY RUN + STOP BAR */}
        <div className="flex items-center gap-3">
          <button
            type="button"
            disabled={isRunning || selectedPending.length === 0}
            onClick={handleStartRun}
            className="flex-1 h-12 rounded-xl bg-blue-600 hover:bg-blue-500 text-white text-sm font-bold inline-flex items-center justify-center gap-2 shadow-lg shadow-blue-900/30 transition-colors disabled:bg-slate-700/60 disabled:text-slate-400 disabled:shadow-none disabled:cursor-not-allowed"
          >
            {isRunning
              ? stopRequested
                ? '⏳ Đang hoàn tất video hiện tại để dừng...'
                : settings.concurrency > 1
                ? `⚙ Đang chạy ${Math.min(settings.concurrency, Math.max(runningChannels.length, selectedPending.length))} luồng song song... (${selectedPending.length} kênh còn lại)`
                : `⚙ Đang chạy một lèo... (${selectedPending.length} kênh còn lại)`
              : selectedPending.length > 0
              ? `▶ Bắt đầu ghép (${selectedPending.length} kênh • ~${totalEstRemaining} video${settings.concurrency > 1 ? ` • ${settings.concurrency} luồng` : ''})`
              : '▶ Bắt đầu ghép (0 kênh)'}
          </button>

          <button
            type="button"
            disabled={!isRunning || stopRequested}
            onClick={handleRequestStop}
            className={`h-12 px-6 rounded-xl text-sm font-bold inline-flex items-center gap-2 border transition-colors shrink-0 ${
              isRunning && !stopRequested
                ? 'bg-red-600/20 hover:bg-red-600 border-red-500/45 text-red-200 hover:text-white'
                : 'bg-slate-800/70 border-slate-700 text-slate-500 cursor-not-allowed'
            }`}
          >
            {stopRequested ? '⏳ Đang dừng...' : '⏹ Dừng chạy'}
          </button>
        </div>
      </div>

      {/* Multi-Row Batch Folder Picker Modal */}
      <BatchFolderModal
        open={batchModalOpen}
        isScanning={isScanning}
        onClose={() => setBatchModalOpen(false)}
        onConfirm={handleConfirmBatchFolders}
        onNotify={showToast}
      />

      {/* Scoped Toast (independent from Tab 1's Toaster) */}
      <div
        className={`fixed bottom-5 right-5 z-50 bg-slate-800 border border-slate-600/80 text-slate-100 text-xs font-medium px-4 py-2.5 rounded-xl shadow-2xl transition-all duration-200 pointer-events-none ${
          toastVisible ? 'opacity-100 translate-y-0' : 'opacity-0 translate-y-2'
        }`}
      >
        {toastMsg}
      </div>
    </div>
  )
}
