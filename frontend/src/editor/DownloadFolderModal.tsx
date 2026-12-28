import { useState, useEffect } from 'react'
import * as VideoEditorAPI from '../../wailsjs/go/main/VideoEditor'
import { DownloadFolderRow } from './types'

interface DownloadFolderModalProps {
  open: boolean
  initialRows: DownloadFolderRow[]
  initialCreateSubfolder: boolean
  onClose: () => void
  onSave: (rows: DownloadFolderRow[], createSubfolder: boolean) => void
}

function padRows(source: DownloadFolderRow[]): DownloadFolderRow[] {
  const minCount = Math.max(4, source.length)
  const result: DownloadFolderRow[] = []
  for (let i = 0; i < minCount; i++) {
    const existing = source[i]
    result.push({
      id: i + 1,
      videoDir: existing?.videoDir || '',
      sessionDir: existing?.sessionDir || '',
    })
  }
  return result
}

export function DownloadFolderModal({
  open,
  initialRows,
  initialCreateSubfolder,
  onClose,
  onSave,
}: DownloadFolderModalProps) {
  const [rows, setRows] = useState<DownloadFolderRow[]>(() => padRows(initialRows))
  const [createSubfolder, setCreateSubfolder] = useState(initialCreateSubfolder)
  const [userToggledSubfolder, setUserToggledSubfolder] = useState(false)
  const [pickingKey, setPickingKey] = useState<string | null>(null)

  useEffect(() => {
    if (open) {
      setRows(padRows(initialRows))
      setCreateSubfolder(initialCreateSubfolder)
      setUserToggledSubfolder(false)
      setPickingKey(null)
    }
  }, [open, initialRows, initialCreateSubfolder])

  if (!open) return null

  const filledVideoRows = rows.filter((r) => r.videoDir.trim() !== '')
  const filledSessionRows = rows.filter((r) => r.sessionDir.trim() !== '')

  const updateSubfolderDefaultIfNeeded = (nextRows: DownloadFolderRow[]) => {
    if (userToggledSubfolder) return
    const videoCount = nextRows.filter((r) => r.videoDir.trim() !== '').length
    if (videoCount >= 2) {
      setCreateSubfolder(false)
    } else if (videoCount <= 1) {
      setCreateSubfolder(true)
    }
  }

  const handleAddRow = () => {
    setRows((prev) => [...prev, { id: prev.length + 1, videoDir: '', sessionDir: '' }])
  }

  const handlePickVideoDir = async (idx: number) => {
    if (pickingKey !== null) return
    setPickingKey(`v-${idx}`)
    try {
      const picked = await VideoEditorAPI.SelectFolder(
        `Dòng ${idx + 1} — Chọn thư mục lưu Video`
      )
      if (picked) {
        setRows((prev) => {
          const next = prev.map((r, i) => (i === idx ? { ...r, videoDir: picked } : r))
          updateSubfolderDefaultIfNeeded(next)
          return next
        })
      }
    } catch {
      // ignore cancel/error
    } finally {
      setPickingKey(null)
    }
  }

  const handlePickSessionDir = async (idx: number) => {
    if (pickingKey !== null) return
    setPickingKey(`s-${idx}`)
    try {
      const picked = await VideoEditorAPI.SelectFolder(
        `Dòng ${idx + 1} — Chọn thư mục lưu File Session`
      )
      if (picked) {
        setRows((prev) => prev.map((r, i) => (i === idx ? { ...r, sessionDir: picked } : r)))
      }
    } catch {
      // ignore cancel/error
    } finally {
      setPickingKey(null)
    }
  }

  const handleClearRow = (idx: number) => {
    setRows((prev) => {
      const next = prev.map((r, i) =>
        i === idx ? { ...r, videoDir: '', sessionDir: '' } : r
      )
      updateSubfolderDefaultIfNeeded(next)
      return next
    })
  }

  const handleSave = () => {
    // Keep only non-empty rows in order (preserving slot order)
    const compact = rows.filter(
      (r) => r.videoDir.trim() !== '' || r.sessionDir.trim() !== ''
    )
    onSave(compact, createSubfolder)
  }

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/75 backdrop-blur-sm p-5"
      onClick={(e) => {
        if (e.target === e.currentTarget && pickingKey === null) onClose()
      }}
    >
      <div className="w-full max-w-4xl bg-slate-900 border border-slate-700/80 rounded-2xl shadow-2xl overflow-hidden flex flex-col">
        {/* Header */}
        <div className="px-5 py-4 border-b border-slate-700/70 flex items-center justify-between">
          <div>
            <h3 className="text-base font-bold text-slate-100">
              📂 Chọn thư mục lưu Video &amp; File Session
            </h3>
            <p className="text-xs text-slate-400 mt-0.5">
              Tải tất cả kênh về chung 1 thư mục: chỉ cần điền Dòng #1. Muốn lưu mỗi kênh 1 thư mục riêng: điền Dòng #1, #2, #3... theo thứ tự kênh.
            </p>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="text-slate-400 hover:text-white text-sm shrink-0 ml-4"
          >
            Đóng ✕
          </button>
        </div>

        {/* Legend bar */}
        <div className="px-5 py-2.5 bg-slate-950/60 border-b border-slate-700/60 flex items-center justify-between gap-3 flex-wrap text-xs text-slate-400">
          <div className="flex items-center gap-2 flex-wrap">
            <span className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-md bg-cyan-500/20 text-cyan-300 font-semibold">
              📂 Màu xanh: Thư mục lưu Video
            </span>
            <span className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-md bg-amber-500/20 text-amber-300 font-semibold">
              📂 Màu cam: Thư mục lưu File Session
            </span>
          </div>
          <button
            type="button"
            onClick={handleAddRow}
            className="text-cyan-400 hover:text-cyan-300 font-semibold"
          >
            + Thêm dòng
          </button>
        </div>

        {/* Rows */}
        <div className="max-h-[370px] overflow-y-auto px-5 py-4 space-y-2.5">
          {rows.map((row, idx) => {
            const hasVideo = row.videoDir.trim() !== ''
            const hasSession = row.sessionDir.trim() !== ''
            const hasAny = hasVideo || hasSession

            return (
              <div
                key={row.id}
                className={`rounded-xl border px-3 py-2.5 flex items-center gap-3 transition-colors ${
                  hasVideo && hasSession
                    ? 'border-emerald-500/45 bg-emerald-500/5'
                    : hasAny
                    ? 'border-cyan-500/35 bg-slate-800/50'
                    : 'border-slate-700/60 bg-slate-800/35'
                }`}
              >
                <div
                  className="w-7 h-7 rounded-lg bg-slate-700/70 text-slate-200 text-xs font-bold flex items-center justify-center shrink-0"
                  title={`Áp dụng cho Kênh #${idx + 1}${idx === 0 ? ' (hoặc tất cả kênh nếu chỉ điền 1 dòng)' : ''}`}
                >
                  #{idx + 1}
                </div>

                <div className="flex-1 min-w-0 space-y-1">
                  <div className="flex items-center gap-2 text-xs truncate" title={row.videoDir || 'Chưa chọn thư mục lưu Video'}>
                    <span className="px-1.5 py-0.5 rounded bg-cyan-500/20 text-cyan-300 font-bold text-[10px] shrink-0">
                      LƯU VIDEO
                    </span>
                    <span className={`truncate ${hasVideo ? 'text-slate-200' : 'text-slate-500'}`}>
                      {row.videoDir || (idx === 0 ? 'Chọn thư mục lưu Video (mặc định)...' : 'Chưa chọn — tự dùng Dòng #1 nếu để trống')}
                    </span>
                  </div>

                  <div className="flex items-center gap-2 text-xs truncate" title={row.sessionDir || 'Chưa chọn thư mục lưu Session'}>
                    <span className="px-1.5 py-0.5 rounded bg-amber-500/20 text-amber-300 font-bold text-[10px] shrink-0">
                      SESSION
                    </span>
                    <span className={`truncate ${hasSession ? 'text-amber-200' : 'text-slate-500'}`}>
                      {row.sessionDir || (idx === 0 ? 'Chọn thư mục lưu File Session (tùy chọn)...' : 'Chưa chọn — tự dùng Session Dòng #1 nếu để trống')}
                    </span>
                  </div>
                </div>

                {/* Two distinct colored folder buttons on the same row */}
                <div className="flex items-center gap-2 shrink-0">
                  <button
                    type="button"
                    disabled={pickingKey !== null}
                    onClick={() => handlePickVideoDir(idx)}
                    title="Chọn thư mục lưu Video"
                    className="h-9 px-3 rounded-lg bg-cyan-600 hover:bg-cyan-500 text-white text-xs font-semibold inline-flex items-center gap-1.5 transition-colors disabled:opacity-50"
                  >
                    <span>📂</span>
                    <span>{pickingKey === `v-${idx}` ? 'Đang mở...' : 'Lưu Video'}</span>
                  </button>

                  <button
                    type="button"
                    disabled={pickingKey !== null}
                    onClick={() => handlePickSessionDir(idx)}
                    title="Chọn thư mục lưu File Session"
                    className="h-9 px-3 rounded-lg bg-amber-600 hover:bg-amber-500 text-white text-xs font-semibold inline-flex items-center gap-1.5 transition-colors disabled:opacity-50"
                  >
                    <span>📂</span>
                    <span>{pickingKey === `s-${idx}` ? 'Đang mở...' : 'Lưu Session'}</span>
                  </button>

                  {hasAny && (
                    <button
                      type="button"
                      disabled={pickingKey !== null}
                      onClick={() => handleClearRow(idx)}
                      title="Xóa dòng này"
                      className="h-9 w-8 rounded-lg border border-slate-700 bg-slate-800/80 text-slate-400 hover:text-red-400 hover:border-red-500/50 text-xs transition-colors disabled:opacity-40"
                    >
                      ✕
                    </button>
                  )}
                </div>
              </div>
            )
          })}
        </div>

        {/* Subfolder toggle + Footer */}
        <div className="px-5 py-3.5 border-t border-slate-700/70 bg-slate-950/45 space-y-3">
          <label className="flex items-center gap-2.5 text-xs text-slate-300 cursor-pointer select-none">
            <input
              type="checkbox"
              checked={createSubfolder}
              onChange={(e) => {
                setUserToggledSubfolder(true)
                setCreateSubfolder(e.target.checked)
              }}
              className="w-4 h-4 accent-cyan-500 cursor-pointer"
            />
            <span>
              Tự tạo thư mục con <code className="text-cyan-300">{'{TênKênh}_{NềnTảng}'}</code> bên trong mỗi thư mục lưu Video
              <span className="text-slate-500 ml-1">
                (nên bật khi dùng 1 thư mục chung; tắt khi đã chọn thư mục riêng từng kênh)
              </span>
            </span>
          </label>

          <div className="flex items-center justify-between gap-3 flex-wrap">
            <span className="text-xs text-slate-400">
              Đã chọn: <strong className="text-cyan-300">{filledVideoRows.length}</strong> thư mục Video •{' '}
              <strong className="text-amber-300">{filledSessionRows.length}</strong> thư mục Session
            </span>

            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={onClose}
                className="h-9 px-4 rounded-lg bg-slate-700/70 hover:bg-slate-700 text-slate-200 text-xs font-semibold transition-colors"
              >
                Hủy
              </button>
              <button
                type="button"
                disabled={filledVideoRows.length === 0}
                onClick={handleSave}
                className="h-9 px-4 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold transition-colors disabled:opacity-40 disabled:cursor-not-allowed"
              >
                ✓ Xác nhận thư mục
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>
  )
}
