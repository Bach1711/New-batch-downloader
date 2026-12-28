import { useState } from 'react'
import App from './App'
import { ShortsMergerTab } from './editor/ShortsMergerTab'

type ShellTab = 'download' | 'merge'

export function AppShell() {
  const [activeTab, setActiveTab] = useState<ShellTab>('download')
  const [isMerging, setIsMerging] = useState(false)
  const [mergeSpeed, setMergeSpeed] = useState(1.1)

  return (
    <div className="min-h-screen bg-slate-900 text-white flex flex-col">
      {/* Compact Top Tab Switcher */}
      <div className="sticky top-0 z-40 bg-slate-900/95 backdrop-blur border-b border-slate-800 px-4 py-2.5">
        <div className="max-w-6xl mx-auto flex items-center justify-center gap-2">
          <button
            type="button"
            onClick={() => setActiveTab('download')}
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
            onClick={() => setActiveTab('merge')}
            className={`px-5 py-2 rounded-xl text-sm font-semibold inline-flex items-center gap-2 border transition-all ${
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
          </button>
        </div>
      </div>

      {/* Both tabs stay mounted simultaneously via CSS hidden so tasks run in parallel */}
      <div className="flex-1">
        <div className={activeTab === 'download' ? 'block' : 'hidden'}>
          <App />
        </div>
        <div className={activeTab === 'merge' ? 'block' : 'hidden'}>
          <ShortsMergerTab
            onRunningChange={setIsMerging}
            onSpeedChange={setMergeSpeed}
          />
        </div>
      </div>
    </div>
  )
}

export default AppShell
