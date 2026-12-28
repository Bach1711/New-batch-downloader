import { useState, useEffect } from 'react'
import * as VideoEditorAPI from '../../wailsjs/go/main/VideoEditor'
import { DownloadedChannelNotice } from './types'

interface SendToMergerModalProps {
  open: boolean
  channels: DownloadedChannelNotice[]
  onClose: () => void
  onConfirm: (pairs: Array<{ noticeId: string; srcDir: string; outDir: string }>) => Promise<void>
}

interface OutRow {
  noticeId: string
  channelName: string
  srcDir: string
  outDir: string
  successCount: number
}

function defaultOutDirFor(srcDir: string): string {
  const trimmed = srcDir.replace(/[\\/]+$/, '')
  return trimmed ? `${trimmed}\\Video ghép` : ''
}

export function SendToMergerModal({
  open,
  channels,
  onClose,
  onConfirm,
}: SendToMergerModalProps) {
  const [rows, setRows] = useState<OutRow[]>([])
  const [pickingIdx, setPickingIdx] = useState<number | null>(null)
  const [submitting, setSubmitting] = useState(false)

  useEffect(() => {
    if (open) {
      setRows(
        channels.map((ch) => ({
          noticeId: ch.id,
          channelName: ch.channelName,
          srcDir: ch.folderPath,
          outDir: defaultOutDirFor(ch.folderPath),
          successCount: ch.successCount,
        }))
      )
      setPickingIdx(null)
      setSubmitting(false)
    }
  }, [open, channels])

  if (!open || rows.length === 0) return null

  const readyRows = rows.filter((r) => r.srcDir.trim() !== '' && r.outDir.trim() !== '')

  const handlePickOutDir = async (idx: number) => {
    if (pickingIdx !== null || submitting) return
    setPickingIdx(idx)
    try {
      const picked = await VideoEditorAPI.SelectFolder(
        `Chọn thư mục xuất ghép cho "${rows[idx].channelName}"`
      )
      if (picked) {
        setRows((prev) => prev.map((r, i) => (i === idx ? { ...r, outDir: picked } : r)))
      }
    } catch {
      // ignore cancel
    } finally {
      setPickingIdx(null)
    }
  }

  const handleSubmit = async () => {
    if (readyRows.length === 0 || submitting) return
    setSubmitting(true)
    try {
      await onConfirm(
        readyRows.map((r) => ({
          noticeId: r.noticeId,
          srcDir: r.srcDir,
          outDir: r.outDir,
        }))
      )
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/75 backdrop-blur-sm p-5"
      onClick={(e) => {
        if (e.target === e.currentTarget && !submitting && pickingIdx === null) onClose()
      }}
    >
      <div className="w-full max-w-3xl bg-slate-900 border border-slate-700/80 rounded-2xl shadow-2xl overflow-hidden flex flex-col">
        {/* Header */}
        <div className="px-5 py-4 border-b border-slate-700/70 flex items-center justify-between">
          <div>
            <h3 className="text-base font-bold text-slate-100">
              🎬 Đưa sang bảng Ghép Shorts ({rows.length} kênh)
            </h3>
            <p className="text-xs text-slate-400 mt-0.5">
              Chọn thư mục xuất cho từng kênh rồi bấm xác nhận — bạn vẫn ở lại nguyên Tab Tải Video.
            </p>
          </div>
          <button
            type="button"
            disabled={submitting}
            onClick={onClose}
            className="text-slate-400 hover:text-white text-sm disabled:opacity-40 ml-4 shrink-0"
          >
            Đóng ✕
          </button>
        </div>

        {/* Rows */}
        <div className="max-h-[340px] overflow-y-auto px-5 py-4 space-y-2.5">
          {rows.map((row, idx) => (
            <div
              key={row.noticeId}
              className="rounded-xl border border-slate-700/70 bg-slate-800/45 px-3.5 py-3 flex items-center gap-3"
            >
              <div className="flex-1 min-w-0 space-y-1.5">
                <div className="flex items-center gap-2 text-xs">
                  <span className="font-semibold text-slate-100 truncate">{row.channelName}</span>
                  <span className="px-2 py-0.5 rounded-full bg-emerald-500/20 text-emerald-300 text-[10.5px] font-semibold shrink-0">
                    ✓ {row.successCount} video
                  </span>
                </div>

                <div className="flex items-center gap-2 text-xs truncate" title={row.srcDir}>
                  <span className="px-1.5 py-0.5 rounded bg-cyan-500/20 text-cyan-300 font-bold text-[10px] shrink-0">
                    NGUỒN
                  </span>
                  <span className="text-slate-300 truncate">{row.srcDir}</span>
                </div>

                <div className="flex items-center gap-2 text-xs truncate" title={row.outDir}>
                  <span className="px-1.5 py-0.5 rounded bg-amber-500/20 text-amber-300 font-bold text-[10px] shrink-0">
                    XUẤT RA
                  </span>
                  <span className="text-amber-200 truncate">{row.outDir || 'Chưa chọn thư mục xuất...'}</span>
                </div>
              </div>

              <button
                type="button"
                disabled={submitting || pickingIdx !== null}
                onClick={() => handlePickOutDir(idx)}
                className="h-9 px-3.5 rounded-lg bg-amber-600 hover:bg-amber-500 text-white text-xs font-semibold shrink-0 transition-colors disabled:opacity-50"
              >
                {pickingIdx === idx ? 'Đang mở...' : '📂 Chọn thư mục xuất'}
              </button>
            </div>
          ))}
        </div>

        {/* Footer */}
        <div className="px-5 py-3.5 border-t border-slate-700/70 bg-slate-950/45 flex items-center justify-between gap-3 flex-wrap">
          <span className="text-xs text-slate-400">
            Sẵn sàng đưa sang bảng Ghép Shorts: <strong className="text-emerald-300">{readyRows.length} kênh</strong>
          </span>
          <div className="flex items-center gap-2">
            <button
              type="button"
              disabled={submitting}
              onClick={onClose}
              className="h-9 px-4 rounded-lg bg-slate-700/70 hover:bg-slate-700 text-slate-200 text-xs font-semibold transition-colors disabled:opacity-40"
            >
              Hủy
            </button>
            <button
              type="button"
              disabled={readyRows.length === 0 || submitting}
              onClick={handleSubmit}
              className="h-9 px-4 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold transition-colors disabled:opacity-40"
            >
              {submitting ? '⏳ Đang quét & đưa sang...' : '✓ Đưa sang bảng Ghép Shorts'}
            </button>
          </div>
        </div>
      </div>
    </div>
  )
}
