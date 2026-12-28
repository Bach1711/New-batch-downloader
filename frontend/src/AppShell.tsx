import { useState, useCallback, useRef } from 'react'
import { toast } from 'sonner'
import App from './App'
import { ShortsMergerTab } from './editor/ShortsMergerTab'
import { SendToMergerModal } from './editor/SendToMergerModal'
import { DownloadedChannelNotice, ExternalChannelImport } from './editor/types'

type ShellTab = 'download' | 'merge'

function extractFolderDisplayName(folderPath: string): string {
  const cleaned = folderPath.replace(/[\\/]+$/, '')
  const parts = cleaned.split(/[\\/]/)
  return parts[parts.length - 1] || folderPath
}

export function AppShell() {
  const [activeTab, setActiveTab] = useState<ShellTab>('download')
  const [isMerging, setIsMerging] = useState(false)
  const [mergeSpeed, setMergeSpeed] = useState(1.1)
  const [downloadedChannels, setDownloadedChannels] = useState<DownloadedChannelNotice[]>([])
  const [sendModalTargets, setSendModalTargets] = useState<DownloadedChannelNotice[]>([])
  const [unreadMergerCount, setUnreadMergerCount] = useState(0)
  const [incomingImport, setIncomingImport] = useState<ExternalChannelImport | null>(null)

  const importKeyRef = useRef(1)
  const activeTabRef = useRef<ShellTab>('download')

  const handleSwitchTab = (tab: ShellTab) => {
    setActiveTab(tab)
    activeTabRef.current = tab
    if (tab === 'merge') {
      setUnreadMergerCount(0)
    }
  }

  const handleChannelDownloaded = useCallback(
    (info: { channelUrl: string; folderPath: string; successCount: number }) => {
      const normPath = info.folderPath.trim()
      if (!normPath) return
      const name = extractFolderDisplayName(normPath)
      setDownloadedChannels((prev) => {
        const idx = prev.findIndex((c) => c.folderPath.toLowerCase() === normPath.toLowerCase())
        if (idx >= 0) {
          return prev.map((c, i) =>
            i === idx
              ? {
                  ...c,
                  successCount: info.successCount,
                  sentToMerger: false,
                }
              : c
          )
        }
        return [
          {
            id: `dl-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`,
            channelUrl: info.channelUrl,
            folderPath: normPath,
            channelName: name,
            successCount: info.successCount,
            sentToMerger: false,
          },
          ...prev,
        ]
      })
    },
    []
  )

  const handleConfirmSendToMerger = async (
    pairs: Array<{ noticeId: string; srcDir: string; outDir: string }>
  ) => {
    if (pairs.length === 0) return
    const sentIds = new Set(pairs.map((p) => p.noticeId))

    setDownloadedChannels((prev) =>
      prev.map((ch) => (sentIds.has(ch.id) ? { ...ch, sentToMerger: true } : ch))
    )
    setSendModalTargets([])

    const nextKey = importKeyRef.current++
    setIncomingImport({
      key: nextKey,
      pairs: pairs.map((p) => ({ srcDir: p.srcDir, outDir: p.outDir })),
    })
  }

  const handleIncomingImported = useCallback((addedCount: number) => {
    if (addedCount > 0) {
      if (activeTabRef.current !== 'merge') {
        setUnreadMergerCount((prev) => prev + addedCount)
      }
      toast.success(`Đã đưa ${addedCount} kênh sang bảng Ghép Shorts!`)
    } else {
      toast.info('Kênh đã tồn tại trong bảng Ghép Shorts.')
    }
  }, [])

  const unsentChannels = downloadedChannels.filter((c) => !c.sentToMerger)

  const downloadedBanner =
    downloadedChannels.length > 0 ? (
      <div className="bg-emerald-950/35 border border-emerald-500/35 rounded-2xl p-4 shadow-lg space-y-3">
        <div className="flex items-center justify-between gap-3 flex-wrap">
          <div className="flex items-center gap-2 text-sm font-semibold text-emerald-300">
            <span>✅</span>
            <span>
              Kênh vừa tải xong — Sẵn sàng đưa sang Ghép Shorts ({downloadedChannels.length})
            </span>
          </div>
          <div className="flex items-center gap-2">
            {unsentChannels.length >= 2 && (
              <button
                type="button"
                onClick={() => setSendModalTargets(unsentChannels)}
                className="px-3.5 py-1.5 rounded-lg bg-cyan-600 hover:bg-cyan-500 text-white text-xs font-semibold transition-colors inline-flex items-center gap-1.5"
              >
                <span>🎬</span>
                <span>Đưa tất cả sang Ghép ({unsentChannels.length} kênh)</span>
              </button>
            )}
            <button
              type="button"
              onClick={() => setDownloadedChannels([])}
              className="px-2.5 py-1.5 rounded-lg bg-slate-800/80 hover:bg-slate-700 text-slate-400 hover:text-white text-xs transition-colors"
              title="Ẩn danh sách kênh vừa tải xong"
            >
              ✕ Ẩn
            </button>
          </div>
        </div>

        <div className="space-y-2 max-h-48 overflow-y-auto">
          {downloadedChannels.map((ch) => (
            <div
              key={ch.id}
              className="rounded-xl bg-slate-900/65 border border-slate-700/70 px-3.5 py-2.5 flex items-center justify-between gap-3 flex-wrap"
            >
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2 text-sm font-semibold text-slate-100">
                  <span className="truncate">{ch.channelName}</span>
                  <span className="px-2 py-0.5 rounded-full bg-emerald-500/20 text-emerald-300 text-[11px] font-semibold shrink-0">
                    ✓ {ch.successCount} video
                  </span>
                </div>
                <div className="text-xs text-slate-400 truncate mt-0.5" title={ch.folderPath}>
                  {ch.folderPath}
                </div>
              </div>

              <div className="flex items-center gap-2 shrink-0">
                {ch.sentToMerger ? (
                  <span className="px-3 py-1.5 rounded-lg bg-emerald-500/15 border border-emerald-500/30 text-emerald-300 text-xs font-semibold">
                    ✓ Đã đưa sang Ghép Shorts
                  </span>
                ) : (
                  <button
                    type="button"
                    onClick={() => setSendModalTargets([ch])}
                    className="px-3.5 py-1.5 rounded-lg bg-blue-600 hover:bg-blue-500 text-white text-xs font-semibold transition-colors inline-flex items-center gap-1.5 shadow-md shadow-blue-900/30"
                  >
                    <span>🎬</span>
                    <span>Đưa sang Ghép Shorts</span>
                  </button>
                )}
              </div>
            </div>
          ))}
        </div>
      </div>
    ) : null

  return (
    <div className="min-h-screen bg-slate-900 text-white flex flex-col">
      {/* Compact Top Tab Switcher */}
      <div className="sticky top-0 z-40 bg-slate-900/95 backdrop-blur border-b border-slate-800 px-4 py-2.5">
        <div className="max-w-6xl mx-auto flex items-center justify-center gap-2.5">
          <button
            type="button"
            onClick={() => handleSwitchTab('download')}
            className={`px-5 py-2 rounded-xl text-sm font-semibold inline-flex items-center gap-2 border transition-all ${
              activeTab === 'download'
                ? 'bg-blue-600 border-blue-400/50 text-white shadow-md shadow-blue-900/40'
                : 'bg-slate-800/70 border-slate-700/70 text-slate-300 hover:text-white hover:bg-slate-800'
            }`}
          >
            <span>⬇</span>
            <span>Tải Video</span>
          </button>

          <button
            type="button"
            onClick={() => handleSwitchTab('merge')}
            className={`relative px-5 py-2 rounded-xl text-sm font-semibold inline-flex items-center gap-2 border transition-all ${
              activeTab === 'merge'
                ? 'bg-blue-600 border-blue-400/50 text-white shadow-md shadow-blue-900/40'
                : 'bg-slate-800/70 border-slate-700/70 text-slate-300 hover:text-white hover:bg-slate-800'
            }`}
          >
            <span>🎬</span>
            <span>Ghép Shorts {mergeSpeed}x</span>
            {isMerging && (
              <span
                className="w-2 h-2 rounded-full bg-emerald-400 animate-pulse"
                title="Đang chạy ghép Shorts"
              />
            )}
            {unreadMergerCount > 0 && (
              <span
                className="absolute -top-2 -right-2 min-w-[20px] h-5 px-1.5 rounded-full bg-red-600 text-white text-[11px] font-bold flex items-center justify-center shadow-lg ring-2 ring-slate-900 animate-bounce"
                title={`${unreadMergerCount} kênh mới được đưa sang bảng Ghép Shorts`}
              >
                {unreadMergerCount}
              </span>
            )}
          </button>
        </div>
      </div>

      {/* Both tabs stay mounted simultaneously via CSS hidden so tasks run in parallel */}
      <div className="flex-1">
        <div className={activeTab === 'download' ? 'block' : 'hidden'}>
          <App
            onChannelDownloaded={handleChannelDownloaded}
            downloadedChannelsBanner={downloadedBanner}
          />
        </div>
        <div className={activeTab === 'merge' ? 'block' : 'hidden'}>
          <ShortsMergerTab
            onRunningChange={setIsMerging}
            onSpeedChange={setMergeSpeed}
            incomingImport={incomingImport}
            onIncomingImported={handleIncomingImported}
          />
        </div>
      </div>

      {/* Popup chọn thư mục xuất khi bấm "Đưa sang Ghép Shorts" ở Tab Tải Video */}
      <SendToMergerModal
        open={sendModalTargets.length > 0}
        channels={sendModalTargets}
        onClose={() => setSendModalTargets([])}
        onConfirm={handleConfirmSendToMerger}
      />
    </div>
  )
}

export default AppShell
