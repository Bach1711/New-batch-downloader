import { useState, useEffect } from 'react'
import * as VideoEditorAPI from '../../wailsjs/go/main/VideoEditor'
import { BatchSlot } from './types'

interface BatchFolderModalProps {
  open: boolean
  isScanning: boolean
  onClose: () => void
  onConfirm: (pairs: Array<{ srcDir: string; outDir: string }>) => Promise<void>
  onNotify: (msg: string) => void
}

function createInitialSlots(): BatchSlot[] {
  return [
    { id: 1, srcDir: '', outDir: '' },
    { id: 2, srcDir: '', outDir: '' },
    { id: 3, srcDir: '', outDir: '' },
    { id: 4, srcDir: '', outDir: '' },
  ]
}

export function BatchFolderModal({
  open,
  isScanning,
  onClose,
  onConfirm,
  onNotify,
}: BatchFolderModalProps) {
  const [slots, setSlots] = useState<BatchSlot[]>(createInitialSlots)
  const [pickingSlotIndex, setPickingSlotIndex] = useState<number | null>(null)

  useEffect(() => {
    if (open) {
      setSlots(createInitialSlots())
      setPickingSlotIndex(null)
    }
  }, [open])

  if (!open) return null

  const readySlots = slots.filter((s) => s.srcDir.trim() !== '' && s.outDir.trim() !== '')
  const partialCount = slots.filter((s) => s.srcDir.trim() !== '' && s.outDir.trim() === '').length

  const handleAddRow = () => {
    setSlots((prev) => [...prev, { id: prev.length + 1, srcDir: '', outDir: '' }])
  }

  const handlePickSlot = async (index: number) => {
    if (pickingSlotIndex !== null || isScanning) return
    const slot = slots[index]
    setPickingSlotIndex(index)
    try {
      if (!slot.srcDir) {
        const picked = await VideoEditorAPI.SelectFolder(
          `Dòng ${index + 1} — Chọn thư mục lấy Video (Nguồn)`
        )
        if (picked) {
          setSlots((prev) =>
            prev.map((item, idx) =>
              idx === index ? { ...item, srcDir: picked, outDir: '' } : item
            )
          )
          onNotify(`Dòng ${index + 1}: Đã chọn nguồn → bấm tiếp 📂 màu cam để chọn thư mục xuất!`)
        }
      } else {
        const picked = await VideoEditorAPI.SelectFolder(
          `Dòng ${index + 1} — Chọn thư mục xuất Video ghép`
        )
        if (picked) {
          setSlots((prev) =>
            prev.map((item, idx) => (idx === index ? { ...item, outDir: picked } : item))
          )
          onNotify(`Dòng ${index + 1}: Đã chọn thư mục xuất!`)
        }
      }
    } catch (err: any) {
      onNotify(`Lỗi mở hộp thoại chọn thư mục: ${err?.message || err}`)
    } finally {
      setPickingSlotIndex(null)
    }
  }

  const handleResetSlot = (index: number) => {
    if (isScanning) return
    setSlots((prev) =>
      prev.map((item, idx) => (idx === index ? { ...item, srcDir: '', outDir: '' } : item))
    )
  }

  const handleConfirmClick = async () => {
    if (readySlots.length === 0 || isScanning) return
    await onConfirm(readySlots.map((s) => ({ srcDir: s.srcDir, outDir: s.outDir })))
  }

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/75 backdrop-blur-sm p-5"
      onClick={(e) => {
        if (e.target === e.currentTarget && !isScanning) onClose()
      }}
    >
      <div className="w-full max-w-3xl bg-slate-900 border border-slate-700/80 rounded-2xl shadow-2xl overflow-hidden flex flex-col">
        {/* Header */}
        <div className="px-5 py-4 border-b border-slate-700/70 flex items-center justify-between">
          <h3 className="text-base font-bold text-slate-100">📂 Chọn hàng loạt thư mục kênh</h3>
          <button
            type="button"
            disabled={isScanning}
            onClick={onClose}
            className="text-slate-400 hover:text-white text-sm disabled:opacity-40"
          >
            Đóng ✕
          </button>
        </div>

        {/* Legend bar */}
        <div className="px-5 py-2.5 bg-slate-950/60 border-b border-slate-700/60 flex items-center justify-between gap-3 flex-wrap text-xs text-slate-400">
          <div className="flex items-center gap-2 flex-wrap">
            <span className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-md bg-cyan-500/20 text-cyan-300 font-semibold">
              📂 Lần 1: Chọn thư mục lấy Video
            </span>
            <span>→</span>
            <span className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-md bg-amber-500/20 text-amber-300 font-semibold">
              📂 Lần 2: Chọn thư mục xuất
            </span>
          </div>
          <button
            type="button"
            disabled={isScanning}
            onClick={handleAddRow}
            className="text-cyan-400 hover:text-cyan-300 font-semibold disabled:opacity-40"
          >
            + Thêm dòng
          </button>
        </div>

        {/* Slot rows */}
        <div className="max-h-[360px] overflow-y-auto px-5 py-4 space-y-2.5">
          {slots.map((slot, idx) => {
            const hasSrc = slot.srcDir !== ''
            const hasBoth = hasSrc && slot.outDir !== ''
            const isPickingThis = pickingSlotIndex === idx

            return (
              <div
                key={slot.id}
                className={`rounded-xl border px-3 py-2.5 flex items-center gap-3 transition-colors ${
                  hasBoth
                    ? 'border-emerald-500/45 bg-emerald-500/5'
                    : hasSrc
                    ? 'border-cyan-500/40 bg-slate-800/50'
                    : 'border-slate-700/60 bg-slate-800/35'
                }`}
              >
                <div className="w-6 h-6 rounded-md bg-slate-700/70 text-slate-300 text-xs font-bold flex items-center justify-center shrink-0">
                  {idx + 1}
                </div>

                <div className="flex-1 min-w-0 space-y-1">
                  {!hasSrc ? (
                    <div className="text-xs text-slate-500">
                      Chưa chọn thư mục — bấm nút 📂 bên phải để chọn thư mục lấy video
                    </div>
                  ) : (
                    <>
                      <div className="flex items-center gap-2 text-xs truncate" title={slot.srcDir}>
                        <span className="px-1.5 py-0.5 rounded bg-cyan-500/20 text-cyan-300 font-bold text-[10px] shrink-0">
                          LẤY VIDEO
                        </span>
                        <span className="text-slate-200 truncate">{slot.srcDir}</span>
                      </div>
                      <div
                        className="flex items-center gap-2 text-xs truncate"
                        title={slot.outDir || 'Chưa chọn thư mục xuất'}
                      >
                        <span className="px-1.5 py-0.5 rounded bg-amber-500/20 text-amber-300 font-bold text-[10px] shrink-0">
                          XUẤT RA
                        </span>
                        <span className={`truncate ${slot.outDir ? 'text-amber-200' : 'text-slate-500'}`}>
                          {slot.outDir || 'Bấm tiếp nút 📂 màu cam bên phải để chọn thư mục xuất...'}
                        </span>
                      </div>
                    </>
                  )}
                </div>

                <button
                  type="button"
                  disabled={isScanning || pickingSlotIndex !== null}
                  onClick={() => handlePickSlot(idx)}
                  className={`h-9 px-3.5 rounded-lg text-xs font-semibold text-white shrink-0 transition-colors disabled:opacity-50 ${
                    !hasSrc
                      ? 'bg-cyan-600 hover:bg-cyan-500'
                      : 'bg-amber-600 hover:bg-amber-500'
                  }`}
                >
                  {isPickingThis
                    ? 'Đang mở...'
                    : !hasSrc
                    ? '📂 Chọn nguồn'
                    : !slot.outDir
                    ? '📂 Chọn nơi xuất'
                    : '📂 Đổi nơi xuất'}
                </button>

                {hasSrc && (
                  <button
                    type="button"
                    disabled={isScanning}
                    onClick={() => handleResetSlot(idx)}
                    title="Xóa / chọn lại dòng này"
                    className="h-8 w-8 rounded-lg border border-slate-700 bg-slate-800/80 text-slate-400 hover:text-red-400 hover:border-red-500/50 text-xs shrink-0 transition-colors disabled:opacity-40"
                  >
                    ✕
                  </button>
                )}
              </div>
            )
          })}
        </div>

        {/* Footer */}
        <div className="px-5 py-3.5 border-t border-slate-700/70 bg-slate-950/40 flex items-center justify-between gap-3 flex-wrap">
          <span className="text-xs text-slate-400">
            {partialCount > 0
              ? `Sẵn sàng: ${readySlots.length} kênh (còn ${partialCount} dòng chưa chọn thư mục xuất)`
              : `Sẵn sàng thêm: ${readySlots.length} kênh`}
          </span>

          <div className="flex items-center gap-2">
            <button
              type="button"
              disabled={isScanning}
              onClick={onClose}
              className="h-9 px-4 rounded-lg bg-slate-700/70 hover:bg-slate-700 text-slate-200 text-xs font-semibold transition-colors disabled:opacity-40"
            >
              Hủy
            </button>
            <button
              type="button"
              disabled={readySlots.length === 0 || isScanning}
              onClick={handleConfirmClick}
              className="h-9 px-4 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold transition-colors disabled:opacity-40"
            >
              {isScanning ? '⏳ Đang quét video...' : '✓ Thêm vào bảng & Quét video'}
            </button>
          </div>
        </div>
      </div>
    </div>
  )
}
