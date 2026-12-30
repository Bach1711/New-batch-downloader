import React, { useState, useEffect, useRef } from 'react'
import { Toaster, toast } from 'sonner'
import * as WailsApp from '../wailsjs/go/main/App'
import * as VideoEditorAPI from '../wailsjs/go/main/VideoEditor'
import { EventsOn } from '../wailsjs/runtime/runtime'
import { DownloadFolderModal } from './editor/DownloadFolderModal'
import { DownloadFolderRow } from './editor/types'

interface AppProps {
  onChannelDownloaded?: (info: { channelUrl: string; folderPath: string; successCount: number }) => void
  downloadedChannelsBanner?: React.ReactNode
}

interface DownloadItem {
  id: number
  url: string
  progress: number
  status: 'pending' | 'downloading' | 'completed' | 'error' | 'stopped'
  error?: string
  platform: string
  date: string
  channelIndex?: number
  channelUrl?: string
  // For retry selection
  selected?: boolean
  // View metadata
  viewCount?: number
  title?: string
}

function App({ onChannelDownloaded, downloadedChannelsBanner }: AppProps = {}) {
  const [outputDir, setOutputDir] = useState('')
  const [sessionDir, setSessionDir] = useState('')
  const [cookiesPath, setCookiesPath] = useState('')
  const [folderRows, setFolderRows] = useState<DownloadFolderRow[]>([])
  const [createChannelSubfolder, setCreateChannelSubfolder] = useState(true)
  const [folderModalOpen, setFolderModalOpen] = useState(false)
  const folderRowsRef = useRef<DownloadFolderRow[]>([])
  const createChannelSubfolderRef = useRef<boolean>(true)
  const [downloads, setDownloads] = useState<DownloadItem[]>([])
  const [isDownloading, setIsDownloading] = useState(false)
  const [nextId, setNextId] = useState(1)
  const [quality, setQuality] = useState('best')
  const [threads, setThreads] = useState(1)
  const [activeTab, setActiveTab] = useState<'download' | 'library'>('download')
  const txtInputRef = useRef<HTMLInputElement>(null)

  // Channel scanning state
  const [channels, setChannels] = useState<string[]>(Array(100).fill(''))
  const [channelsExpanded, setChannelsExpanded] = useState(false)
  const [scannedVideos, setScannedVideos] = useState<DownloadItem[]>([])
  const [hasScannedVideos, setHasScannedVideos] = useState(false)
  const [channelFilter, setChannelFilter] = useState<number | null>(null)
  const [statusFilter, setStatusFilter] = useState<'all' | 'pending' | 'completed' | 'error'>('all')
  const [viewFilter, setViewFilter] = useState<number | null>(null)
  const [isScanningChannel, setIsScanningChannel] = useState(false)
  const [isChannelCycling, setIsChannelCycling] = useState(false)
  const [cycleStatus, setCycleStatus] = useState('')

  // Cycle tracking state
  const [cycleChannelList, setCycleChannelList] = useState<DownloadItem[]>([])
  const [cycleCurrentChannelIndex, setCycleCurrentChannelIndex] = useState(0)
  const [cycleTotalVideos, setCycleTotalVideos] = useState(0)
  const [cycleCompletedVideos, setCycleCompletedVideos] = useState(0)

  // Session state
  const [currentSession, setCurrentSession] = useState<{
    sessionID: string
    sessionDir: string
    totalChannels: number
    currentIndex: number
    isRunning: boolean
    isCompleted: boolean
    channels: any[]
  } | null>(null)

  // Update state
  const [updateStatus, setUpdateStatus] = useState<'idle' | 'checking' | 'available' | 'downloading' | 'installing' | 'done' | 'error'>('idle')
  const [updateInfo, setUpdateInfo] = useState<{current: string; latest: string} | null>(null)
  const [updateProgress, setUpdateProgress] = useState({percent: 0, status: ''})
  const [updateError, setUpdateError] = useState('')

  // Paused session state (for resume)
  const [pausedSession, setPausedSession] = useState<{
    sessionFile: string
    pendingCount: number
    totalCount: number
    hasSession: boolean
  }>({
    sessionFile: '',
    pendingCount: 0,
    totalCount: 0,
    hasSession: false
  })

  // Current progress file path (set when importing)
  const [currentProgressFile, setCurrentProgressFile] = useState('')

  // Ref for storing channel videos during scan
  const allChannelVideosRef = useRef<{ [key: string]: string[] }>({})

  // Ref for cycle channel list (to avoid stale state)
  const cycleChannelListRef = useRef<DownloadItem[]>([])
  const cycleCurrentChannelIndexRef = useRef(0)

  // Ref to track if cycling should stop (set when user clicks stop)
  const stopCyclingRef = useRef(false)

  // Refs for beforeunload handler to access latest state without dependency array
  const isDownloadingRef = useRef(false)
  const isChannelCyclingRef = useRef(false)
  const currentSessionRef = useRef<{
    sessionID: string
    sessionDir: string
    totalChannels: number
    currentIndex: number
    isRunning: boolean
    isCompleted: boolean
    channels: any[]
  } | null>(null)
  const downloadsRef = useRef<DownloadItem[]>([])

  // Ref for hasScannedVideos to avoid stale closure in event listeners
  const hasScannedVideosRef = useRef(false)

  // Retry selection state
  const [selectedForRetry, setSelectedForRetry] = useState<Set<number>>(new Set())
  const [selectAllCompleted, setSelectAllCompleted] = useState(false)
  const selectAllCompletedRef = useRef(false)
  const [selectAllCompletedRender, setSelectAllCompletedRender] = useState(false)

  useEffect(() => {
    selectAllCompletedRef.current = selectAllCompleted
    setSelectAllCompletedRender(selectAllCompleted)
  }, [selectAllCompleted])

  // Keep state refs in sync for beforeunload handler
  useEffect(() => { isDownloadingRef.current = isDownloading }, [isDownloading])
  useEffect(() => { isChannelCyclingRef.current = isChannelCycling }, [isChannelCycling])
  useEffect(() => { currentSessionRef.current = currentSession }, [currentSession])
  useEffect(() => { downloadsRef.current = downloads }, [downloads])
  useEffect(() => { hasScannedVideosRef.current = hasScannedVideos }, [hasScannedVideos])
  useEffect(() => { folderRowsRef.current = folderRows }, [folderRows])
  useEffect(() => { createChannelSubfolderRef.current = createChannelSubfolder }, [createChannelSubfolder])

  // Helpers for per-channel multi-folder mapping (row #1 = default / shared fallback)
  const getVideoDirForChannel = (channelIdx1Based: number): string => {
    const rows = folderRowsRef.current
    if (rows.length === 0) return outputDir
    const targetRow = rows[channelIdx1Based - 1]
    return targetRow?.videoDir?.trim() || rows[0]?.videoDir?.trim() || outputDir
  }

  const getSessionDirForChannel = (channelIdx1Based: number): string => {
    const rows = folderRowsRef.current
    if (rows.length === 0) return sessionDir
    const targetRow = rows[channelIdx1Based - 1]
    return targetRow?.sessionDir?.trim() || rows[0]?.sessionDir?.trim() || sessionDir
  }

  const hasMultipleSessionDirs = (): boolean => {
    const unique = new Set(
      folderRowsRef.current.map(r => r.sessionDir.trim().toLowerCase()).filter(Boolean)
    )
    return unique.size > 1
  }

  const resolveTargetDirForChannel = async (channelUrl: string, channelIdx1Based: number): Promise<string> => {
    const baseDir = getVideoDirForChannel(channelIdx1Based)
    if (!baseDir) return ''
    if (createChannelSubfolderRef.current && channelUrl && channelUrl !== 'unknown') {
      const sub = await WailsApp.CreateChannelFolder(channelUrl, baseDir)
      if (sub) return sub
    }
    return baseDir
  }

  const handleSaveDownloadFolders = async (rows: DownloadFolderRow[], shouldCreateSubfolder: boolean) => {
    setFolderRows(rows)
    setCreateChannelSubfolder(shouldCreateSubfolder)
    const primaryVideo = rows[0]?.videoDir?.trim() || ''
    const primarySession = rows[0]?.sessionDir?.trim() || ''
    setOutputDir(primaryVideo)
    setSessionDir(primarySession)
    try {
      await VideoEditorAPI.SetActiveSessionDirectory(primarySession, false)
    } catch (e) {
      console.error('SetActiveSessionDirectory error:', e)
    }
    setFolderModalOpen(false)
    const vCount = rows.filter(r => r.videoDir.trim() !== '').length
    const sCount = rows.filter(r => r.sessionDir.trim() !== '').length
    if (vCount <= 1) {
      toast.success('Đã chọn thư mục lưu chung cho tất cả kênh')
    } else {
      toast.success(`Đã cấu hình ${vCount} thư mục Video & ${sCount} thư mục Session theo từng kênh`)
    }
  }

  const handleSelectCookiesFile = async () => {
    try {
      const picked = await VideoEditorAPI.SelectCookiesFile()
      if (picked) {
        setCookiesPath(picked)
        toast.success('Đã gắn file cookies.txt cho yt-dlp (giảm lỗi chống bot YouTube)')
      }
    } catch (e) {
      toast.error('Không thể chọn file cookies: ' + String(e))
    }
  }

  const handleClearCookiesFile = async () => {
    try {
      await VideoEditorAPI.ClearCookiesFile()
      setCookiesPath('')
      toast.info('Đã gỡ file cookies.txt')
    } catch {
      // ignore
    }
  }

  // Save session before window closes
  useEffect(() => {
    const handleBeforeUnload = async (e: BeforeUnloadEvent) => {
      if (isDownloadingRef.current || isChannelCyclingRef.current) {
        e.preventDefault()
        e.returnValue = ''
        try {
          await WailsApp.StopDownload()
          stopCyclingRef.current = true
          const activeList = hasScannedVideosRef.current ? scannedVideos : downloads
          if (activeList.length > 0) {
            const videosToUpdate = activeList.map(v => ({
              url: v.url,
              status: v.status === 'downloading' ? 'pending' : v.status
            }))
            await WailsApp.UpdateBatchVideoStatus(videosToUpdate)
          }
        } catch (_) {}
      }
    }
    window.addEventListener('beforeunload', handleBeforeUnload)
    return () => window.removeEventListener('beforeunload', handleBeforeUnload)
  }, [])

  // Auto-check for updates on mount (no toast, just display version)
  useEffect(() => {
    WailsApp.CheckForUpdate().then(info => {
      setUpdateInfo({ current: info.current, latest: info.latest })
      if (info.hasUpdate) {
        setUpdateStatus('available')
      }
    }).catch(() => {})
  }, [])

  useEffect(() => {
    EventsOn('download-progress', (data: any) => {
      const progress = data.progress || 0
      // Update downloads list
      setDownloads(prev => prev.map(item =>
        item.url === data.url
          ? { ...item, progress: progress, status: 'downloading' as const }
          : item
      ))
      // Also update scannedVideos if in cycle mode
      if (hasScannedVideosRef.current) {
        setScannedVideos(prev => prev.map(item =>
          item.url === data.url
            ? { ...item, progress: progress, status: 'downloading' as const }
            : item
        ))
      }
    })

    EventsOn('download-started', (data: any) => {
      setDownloads(prev => prev.map(item =>
        item.url === data.url
          ? { ...item, status: 'downloading' }
          : item
      ))
    })

    EventsOn('download-completed', (data: any) => {
      const updatedStatus = data.success ? 'completed' : 'error'
      const updatedProgress = data.success ? 100 : undefined
      
      // Update downloads list
      setDownloads(prev => prev.map(item =>
        item.url === data.url
          ? {
              ...item,
              progress: updatedProgress ?? item.progress,
              status: updatedStatus,
              error: data.error
            }
          : item
      ))
      
      // Also update scannedVideos
      if (hasScannedVideosRef.current) {
        setScannedVideos(prev => prev.map(item =>
          item.url === data.url
            ? {
                ...item,
                progress: updatedProgress ?? item.progress,
                status: updatedStatus,
                error: data.error
              }
            : item
        ))
      }
    })

    EventsOn('download-stopped', () => {
      // Silent, no toast
    })

    EventsOn('all-downloads-stopped', (data: any) => {
      setDownloads(prev => prev.map(item =>
        item.status === 'downloading'
          ? { ...item, status: 'stopped', progress: 0 }
          : item
      ))
      // Also update scannedVideos
      if (hasScannedVideosRef.current) {
        setScannedVideos(prev => prev.map(item =>
          item.status === 'downloading'
            ? { ...item, status: 'stopped', progress: 0 }
            : item
        ))
      }
    })

    EventsOn('download-failed-report', (data: any) => {
      // Silent, no toast for failed report
    })

    EventsOn('batch-download-completed', (data: any) => {
      // Silent, handled by cycle completion
    })

    EventsOn('update-progress', (data: any) => {
      setUpdateProgress({percent: data.Percent, status: data.Status})
      if (data.Percent === 100 && data.Status.includes('Hoan tat')) {
        setUpdateStatus('done')
      }
    })
  }, [])

  // Load session on mount (only if outputDir is set)
  useEffect(() => {
    if (outputDir) {
      loadSession()
    }
  }, [outputDir])

  const loadSession = async () => {
    if (!outputDir) return
    
    try {
      // Kiểm tra phiên tạm dừng (sử dụng CheckAndLoadPausedSession)
      const pausedResult = await WailsApp.CheckAndLoadPausedSession(outputDir)
      console.log('[DEBUG] CheckAndLoadPausedSession result:', pausedResult)
      
      if (pausedResult.hasSession) {
        setPausedSession({
          sessionFile: pausedResult.sessionFile as string,
          pendingCount: pausedResult.pendingCount as number,
          totalCount: pausedResult.totalCount as number,
          hasSession: true
        })
        toast.info(`Tìm thấy phiên: ${pausedResult.pendingCount}/${pausedResult.totalCount} video đang chờ. Bấm "Phiên" để kích hoạt.`)
        return
      }
      
      console.log('[DEBUG] Không có phiên nào:', pausedResult.message)
      // Xóa trạng thái paused nếu không có session
      setPausedSession({
        sessionFile: '',
        pendingCount: 0,
        totalCount: 0,
        hasSession: false
      })
    } catch (err) {
      console.error('Load session error:', err)
    }
  }

  // Xử lý bấm nút Phiên - kích hoạt phiên gần nhất
  const handleSessionClick = async () => {
    if (!outputDir) {
      toast.error('Vui lòng chọn thư mục lưu trước')
      return
    }

    try {
      // Kích hoạt phiên gần nhất
      const result = await WailsApp.ActivateLastSession(outputDir)

      if (result.success) {
        const pendingCount = result.pendingCount as number
        const totalCount = result.totalCount as number
        const pendingURLs = result.pendingURLs as string[]

        if (pendingCount === 0) {
          toast.success('Phiên đã hoàn thành - không còn video nào đang chờ')
          setPausedSession({
            sessionFile: '',
            pendingCount: 0,
            totalCount: 0,
            hasSession: false
          })
          return
        }

        toast.info(`Đã kích hoạt phiên: ${pendingCount}/${totalCount} video đang chờ`)

        // Chuyển URL thành danh sách video
        const newVideos: DownloadItem[] = pendingURLs.map((url, idx) => ({
          id: Date.now() + idx,
          url: url,
          progress: 0,
          status: 'pending' as const,
          platform: getDomain(url),
          date: new Date().toISOString()
        }))

        // Thêm vào danh sách tải
        setDownloads(newVideos)
        setHasScannedVideos(false)
        hasScannedVideosRef.current = false

        // Cập nhật trạng thái paused
        setPausedSession({
          sessionFile: result.sessionFile as string,
          pendingCount: pendingCount,
          totalCount: totalCount,
          hasSession: true
        })

        // Tự động bắt đầu tải
        if (pendingCount > 0) {
          handleStartDownload()
        }
      } else {
        toast.info(result.message as string || 'Không có phiên nào để kích hoạt')
      }
    } catch (err) {
      console.error('Session click error:', err)
      toast.error('Lỗi khi kích hoạt phiên')
    }
  }

  // Helper functions
  const getDomain = (url: string) => {
    try {
      const domain = new URL(url).hostname
      if (domain.includes('youtube') || domain.includes('youtu.be')) return 'YouTube'
      if (domain.includes('tiktok')) return 'TikTok'
      if (domain.includes('facebook') || domain.includes('fb')) return 'Facebook'
      if (domain.includes('instagram')) return 'Instagram'
      if (domain.includes('twitter') || domain.includes('x.com')) return 'X/Twitter'
      if (domain.includes('vimeo')) return 'Vimeo'
      return domain
    } catch {
      return 'Unknown'
    }
  }

  const getUsernameFromUrl = (url: string) => {
    try {
      // TikTok: @username
      const tiktokMatch = url.match(/tiktok\.com\/@([^/?]+)/)
      if (tiktokMatch) return tiktokMatch[1].replace('@', '').split('/')[0].split('?')[0]

      // YouTube: /channel/ID or /c/username or /@username
      const ytChannelMatch = url.match(/youtube\.com\/channel\/([^/?]+)/)
      if (ytChannelMatch) return ytChannelMatch[1]
      const ytCMatch = url.match(/youtube\.com\/c\/([^/?]+)/)
      if (ytCMatch) return ytCMatch[1]
      const ytAtMatch = url.match(/youtube\.com\/@([^/?]+)/)
      if (ytAtMatch) return ytAtMatch[1]

      // Facebook: facebook.com/username or facebook.com/profile.php?id=ID
      const fbMatch = url.match(/facebook\.com\/([^/?]+)/)
      if (fbMatch && fbMatch[1] !== 'profile.php') return fbMatch[1]

      // Instagram
      const igMatch = url.match(/instagram\.com\/([^/?]+)/)
      if (igMatch) return igMatch[1]

      // Default: use domain
      return new URL(url).hostname.replace(/^www\./, '').replace(/\..+$/, '')
    } catch {
      return 'unknown'
    }
  }

  const getPlatformColor = (platform: string) => {
    switch (platform) {
      case 'YouTube': return 'bg-red-500'
      case 'TikTok': return 'bg-pink-500'
      case 'Facebook': return 'bg-blue-600'
      case 'Instagram': return 'bg-gradient-to-r from-purple-500 to-pink-500'
      case 'X/Twitter': return 'bg-gray-800'
      case 'Vimeo': return 'bg-cyan-500'
      default: return 'bg-slate-500'
    }
  }

  const truncateUrl = (url: string) => {
    if (url.length > 60) {
      return url.substring(0, 60) + '...'
    }
    return url
  }

  const setCycleCurrentChannelVideos = (videos: string[]) => {
    // This is used for UI display during cycling
  }

  const playCompletionSound = () => {
    try {
      const audioContext = new (window.AudioContext || (window as any).webkitAudioContext)()
      const osc1 = audioContext.createOscillator()
      const gain1 = audioContext.createGain()
      osc1.type = 'sine'
      osc1.frequency.setValueAtTime(880, audioContext.currentTime)
      gain1.gain.setValueAtTime(0.001, audioContext.currentTime)
      gain1.gain.exponentialRampToValueAtTime(0.3, audioContext.currentTime + 0.05)
      gain1.gain.exponentialRampToValueAtTime(0.001, audioContext.currentTime + 0.2)
      osc1.connect(gain1)
      gain1.connect(audioContext.destination)
      osc1.start()
      osc1.stop(audioContext.currentTime + 0.2)

      const osc2 = audioContext.createOscillator()
      const gain2 = audioContext.createGain()
      osc2.type = 'sine'
      osc2.frequency.setValueAtTime(1320, audioContext.currentTime + 0.15)
      gain2.gain.setValueAtTime(0.001, audioContext.currentTime + 0.15)
      gain2.gain.exponentialRampToValueAtTime(0.3, audioContext.currentTime + 0.2)
      gain2.gain.exponentialRampToValueAtTime(0.001, audioContext.currentTime + 0.35)
      osc2.connect(gain2)
      gain2.connect(audioContext.destination)
      osc2.start(audioContext.currentTime + 0.15)
      osc2.stop(audioContext.currentTime + 0.35)
    } catch {
      // Ignore audio errors
    }
  }

  // Handlers
  const handleSelectDirectory = async () => {
    const dir = await WailsApp.SelectDirectory()
    if (dir) {
      setOutputDir(dir)
      toast.success('Đã chọn thư mục lưu video')
    }
  }

  const handleSelectSessionDirectory = async () => {
    const dir = await WailsApp.SelectSessionDirectory()
    if (dir) {
      setSessionDir(dir)
      toast.success('Đã chọn thư mục lưu file Session')
    }
  }

  const handleAddUrls = async (text: string) => {
    const rawUrls: string[] = []
    for (const rawLine of text.split(/\r?\n/)) {
      // Hỗ trợ cả file failed_downloads_*.txt (dạng: https://... | thông báo lỗi)
      const beforePipe = rawLine.split('|')[0].trim()
      if (!beforePipe) continue
      const match = beforePipe.match(/https?:\/\/[^\s"',<>]+/)
      if (match && match[0]) {
        const cleaned = match[0].replace(/[\s\u0000-\u001F\u007F-\u009F]+$/, '')
        if (cleaned) rawUrls.push(cleaned)
      }
    }

    const validatedUrls = Array.from(new Set(rawUrls))

    const isTikTokUrl = (u: string) => {
      try {
        return new URL(u).hostname.includes('tiktok')
      } catch {
        return false
      }
    }
    const prioritized = [
      ...validatedUrls.filter(l => isTikTokUrl(l.trim())),
      ...validatedUrls.filter(l => !isTikTokUrl(l.trim()))
    ]

    if (prioritized.length === 0) {
      toast.warning('Không tìm thấy link hợp lệ nào trong file')
      return
    }

    // Clear scannedVideos when adding URLs manually to avoid confusion
    setScannedVideos([])

    // Capture startId so background fetch closures match the right items
    const startId = nextId

    // Create items immediately with pending state
    const newItems: DownloadItem[] = prioritized.map((url, idx) => ({
      id: startId + idx,
      url,
      progress: 0,
      status: 'pending' as const,
      platform: getDomain(url),
      date: new Date().toISOString()
    }))

    setNextId(prev => prev + prioritized.length)
    setDownloads(prev => [...prev, ...newItems])
    toast.success(`Đã thêm ${prioritized.length} link`)

    // Chỉ lấy tiêu đề ngầm cho batch nhỏ (<= 15 link) với tối đa 2 luồng
    // Tránh mở hàng chục/trăm tiến trình yt-dlp.exe cùng lúc khi import file failed links lớn
    if (prioritized.length <= 15) {
      let cursor = 0
      const runWorker = async () => {
        while (cursor < prioritized.length) {
          const currentIdx = cursor++
          const url = prioritized[currentIdx]
          try {
            const result = await WailsApp.FetchVideoMetadata(url)
            if (result && result.success && result.title) {
              setDownloads(prev =>
                prev.map(item =>
                  item.id === startId + currentIdx
                    ? { ...item, title: String(result.title ?? ''), viewCount: Number(result.viewCount ?? 0) }
                    : item
                )
              )
            }
          } catch {
            // Silently ignore metadata fetch errors
          }
        }
      }
      const workers = Math.min(2, prioritized.length)
      for (let w = 0; w < workers; w++) {
        void runWorker()
      }
    }
  }

  // Dùng hộp thoại Windows gốc của Go thay vì <input type="file"> của WebView2 để tránh lỗi tắt app
  const handleImportLink = async () => {
    try {
      const content = await VideoEditorAPI.SelectAndReadLinkFile()
      if (!content) return
      await handleAddUrls(content)
    } catch (e) {
      console.error('[IMPORT LINK] Lỗi:', e)
      toast.error('Lỗi đọc file link: ' + String(e))
    }
  }

  const handleLinkFileChange = (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0]
    if (!file) return
    const reader = new FileReader()
    reader.onload = (ev) => handleAddUrls(ev.target?.result as string)
    reader.readAsText(file)
    if (txtInputRef.current) txtInputRef.current.value = ''
  }

  // Import Session CSV - khôi phục tất cả video từ file session
  const handleImportSession = async () => {
    try {
      const result = await WailsApp.ImportSessionCSV()
      console.log('[IMPORT SESSION] Kết quả:', result)

      if (!result.success) {
        if (result.message === 'Đã hủy') {
          return
        }
        toast.error(result.message || 'File không hợp lệ')
        return
      }

      const allVideos = result.allVideos as any[]
      if (!allVideos || allVideos.length === 0) {
        toast.warning('File không có video nào')
        return
      }

      // Xây dựng map channelUrl -> channelIndex để gán đúng kênh
      const channelUrls: string[] = []
      const channelUrlToIndex: { [key: string]: number } = {}
      allVideos.forEach((v: any) => {
        const chUrl = v.ChannelURL || v.channelURL || ''
        if (chUrl && !channelUrlToIndex[chUrl]) {
          channelUrlToIndex[chUrl] = channelUrls.length + 1
          channelUrls.push(chUrl)
        }
      })
      console.log('[IMPORT SESSION] Channel map:', channelUrlToIndex)

      // Chuyển đổi dữ liệu thành DownloadItem, giữ nguyên status gốc
      const importItems: DownloadItem[] = allVideos.map((v: any, idx: number) => {
        const chUrl = v.ChannelURL || v.channelURL || ''
        const channelIndex = channelUrlToIndex[chUrl] || 0
        const rawStatus = (v.Status || v.status || 'pending').toLowerCase()
        
        // Xác định status từ CSV
        let status: 'pending' | 'completed' | 'error' | 'downloading' | 'stopped' = 'pending'
        if (rawStatus === 'success' || rawStatus === 'hoàn thành') {
          status = 'completed'
        } else if (rawStatus === 'error' || rawStatus === 'lỗi') {
          status = 'error'
        }

        return {
          id: Date.now() + idx,
          url: v.VideoURL || v.videoURL || '',
          progress: status === 'completed' ? 100 : 0,
          status: status,
          platform: v.Platform || v.platform || getDomain(v.VideoURL || ''),
          date: new Date().toISOString(),
          channelIndex: channelIndex,
          channelUrl: chUrl,
          viewCount: typeof v.View === 'number' ? v.View : (parseInt(v.View) || undefined),
          title: v.Title || v.title || '',
        }
      })

      // Nạp vào downloads queue
      setDownloads(importItems)
      setHasScannedVideos(false)
      // Reset filters để hiển thị tất cả video sau khi import
      setStatusFilter('all')
      setChannelFilter(null)

      // Lưu counts để hiển thị filter
      const pendingCount = result.pendingCount || importItems.filter(v => v.status === 'pending').length
      const successCount = result.successCount || importItems.filter(v => v.status === 'completed').length
      const errorCount = result.errorCount || importItems.filter(v => v.status === 'error').length

      console.log('[IMPORT SESSION] Đã nạp', importItems.length, 'video từ', channelUrls.length, 'kênh')
      toast.success(`Đã nạp ${importItems.length} video (pending: ${pendingCount}, thành công: ${successCount}, lỗi: ${errorCount})`)

    } catch (e) {
      console.error('[IMPORT SESSION] Lỗi:', e)
      toast.error('Lỗi khi import session: ' + String(e))
    }
  }

  // Scan channels and populate scannedVideos
  const handleScanChannel = async () => {
    const validChannels = channels
      .map((url, idx) => ({ url: url.trim(), idx }))
      .filter(c => c.url && (c.url.startsWith('http://') || c.url.startsWith('https://')))

    if (validChannels.length === 0) {
      toast.error('Vui lòng nhập ít nhất 1 link kênh')
      return
    }

    if (!outputDir) {
      toast.error('Vui lòng chọn thư mục lưu file trước')
      return
    }

    // Xác định platform chính (lấy từ kênh đầu tiên)
    const firstPlatform = getDomain(validChannels[0].url)

    // Tạo session mới
    try {
      console.log('[DEBUG] Gọi CreateSession với outputDir:', outputDir)
      const sessionResult = await WailsApp.CreateSession(outputDir, firstPlatform, validChannels.map(c => c.url))
      console.log('[DEBUG] CreateSession kết quả:', sessionResult)
      
      if (!sessionResult.success) {
        toast.error('Không thể tạo session: ' + sessionResult.error)
        return
      }
      
      console.log('[DEBUG] Session file path:', sessionResult.sessionFile)
      
      // Cập nhật session state
      setCurrentSession({
        sessionID: sessionResult.sessionID,
        sessionDir: sessionResult.sessionDir,
        totalChannels: sessionResult.totalChannels,
        currentIndex: 0,
        isRunning: true,
        isCompleted: false,
        channels: validChannels.map((c, i) => ({
          url: c.url,
          status: 'pending',
          index: i + 1
        }))
      })
      
      toast.info(`Đã tạo phiên: ${sessionResult.sessionID}`)
    } catch (err) {
      console.error('Create session error:', err)
    }

    const totalChannels = validChannels.length
    setIsScanningChannel(true)
    setIsChannelCycling(true)
    setCycleChannelList(validChannels.map(c => ({ url: c.url } as DownloadItem)))
    setCycleCurrentChannelIndex(0)
    setCycleTotalVideos(0)
    setCycleCompletedVideos(0)
    setCycleStatus(`Đang quét kênh 1/${totalChannels}...`)
    setChannelFilter(null)
    toast.info(`Bắt đầu quét ${totalChannels} kênh...`)

    try {
      allChannelVideosRef.current = {}
      let successCount = 0
      let failCount = 0
      let allVideos: DownloadItem[] = []

      for (let i = 0; i < validChannels.length; i++) {
        const { url: channelUrl, idx: channelIdx } = validChannels[i]
        setCycleStatus(`Đang quét kênh ${i + 1}/${totalChannels}: ${truncateUrl(channelUrl)}`)

        try {
          const details = await WailsApp.GetChannelVideosWithDetails(channelUrl)
          if (details && details.length > 0) {
            const uniqueUrls = Array.from(new Set(details.map(d => d.url)))
            const urlToMeta = new Map(details.map(d => [d.url, d]))
            allChannelVideosRef.current[channelUrl] = uniqueUrls
            successCount++

            // Create progress file for this channel immediately after scanning
            const chVideoDir = getVideoDirForChannel(i + 1)
            if (chVideoDir) {
              try {
                const csvPath = await WailsApp.CreateChannelProgressCsv(channelUrl, chVideoDir, uniqueUrls)
                if (csvPath) {
                  toast.info(`Đã lưu danh sách: progress.csv`)
                  setCurrentProgressFile(csvPath)
                }
              } catch (txtErr) {
                console.error('CreateChannelProgressCSV error:', txtErr)
              }
            }

            const channelVideos: DownloadItem[] = uniqueUrls.map((url, idx) => {
              const meta = urlToMeta.get(url)
              return {
                id: Date.now() + i * 10000 + idx,
                url,
                progress: 0,
                status: 'pending' as const,
                platform: getDomain(url),
                channelIndex: i + 1,
                channelUrl: channelUrl,
                date: new Date().toISOString(),
                viewCount: meta?.viewCount ?? 0,
                title: meta?.title ?? '',
              }
            })
            allVideos = [...allVideos, ...channelVideos]

            // Cập nhật session với danh sách video đã quét
            try {
              // Thêm video vào session CSV (mỗi dòng = 1 video)
              const videosToAdd = uniqueUrls.map((videoUrl: string) => {
                const meta = urlToMeta.get(videoUrl)
                return {
                  channelURL: channelUrl,
                  platform: getDomain(videoUrl),
                  username: getUsernameFromUrl(channelUrl),
                  videoURL: videoUrl,
                  title: meta?.title ?? '',
                  viewCount: String(meta?.viewCount ?? 0)
                }
              })
              await WailsApp.AddVideosToSession(videosToAdd)
            } catch (e) {
              console.error('AddVideosToSession error:', e)
            }

            toast.success(`Kênh ${i + 1}: Tìm thấy ${uniqueUrls.length} video`)
          } else {
            failCount++
            allChannelVideosRef.current[channelUrl] = []
            toast.warning(`Kênh ${i + 1}: Không tìm thấy video nào`)
          }
        } catch (err) {
          failCount++
          allChannelVideosRef.current[channelUrl] = []
          toast.error(`Kênh ${i + 1}: Lỗi - ${String(err)}`)
        }
      }

      if (successCount === 0) {
        toast.error('Không tìm thấy video nào từ tất cả các kênh')
        setIsScanningChannel(false)
        setIsChannelCycling(false)
        setCycleStatus('')
        // Xóa session nếu không có video
        WailsApp.ClearSession()
        setCurrentSession(null)
        return
      }

      // Cập nhật session với danh sách video đã quét
      if (currentSession) {
        setCurrentSession(prev => prev ? {
          ...prev,
          channels: validChannels.map((c, i) => ({
            ...prev.channels[i],
            status: allChannelVideosRef.current[c.url]?.length > 0 ? 'scanned' : 'failed'
          }))
        } : null)
      }

      setScannedVideos(allVideos)
      setHasScannedVideos(true)
      hasScannedVideosRef.current = true
      // Reset filters để hiển thị tất cả video sau khi quét
      setStatusFilter('all')
      setChannelFilter(null)
      setCycleStatus(`Quét xong: ${successCount} kênh, ${allVideos.length} video`)
      toast.success(`Quét xong: ${successCount} kênh có video${failCount > 0 ? `, ${failCount} kênh thất bại` : ''}. Nhấn "Tải" để bắt đầu tải.`)
      console.log('[SCAN] Đã set scannedVideos với', allVideos.length, 'video, statusFilter = all')
      setIsScanningChannel(false)
    } catch (err) {
      toast.error('Quét link kênh thất bại: ' + String(err))
      setIsScanningChannel(false)
      setIsChannelCycling(false)
      setCycleStatus('')
      // Xóa session nếu lỗi
      WailsApp.ClearSession()
      setCurrentSession(null)
    }
  }

  // Stop the download cycle
  const handleStopCycle = () => {
    setIsChannelCycling(false)
    hasScannedVideosRef.current = false
    setIsDownloading(false)
    cycleCurrentChannelIndexRef.current = 0
    setScannedVideos(prev => prev.map(v =>
      v.status === 'downloading' ? { ...v, status: 'pending' as const } : v
    ))
    setDownloads([])
    
    // Cập nhật session
    if (currentSession) {
      WailsApp.StopSession()
      setCurrentSession(prev => prev ? { ...prev, isRunning: false } : null)
    }
    
    toast.info('Đã dừng tải kênh')
  }

  // Start downloading scanned videos with auto-advance
  const handleStartScannedDownload = () => {
    if (!outputDir) {
      toast.error('Vui lòng chọn thư mục lưu file trước')
      return
    }

    if (scannedVideos.length === 0) {
      toast.error('Không có video nào để tải')
      return
    }

    const channelIndices = [...new Set(
      scannedVideos.map(v => v.channelIndex).filter((x): x is number => x !== undefined)
    )].sort((a, b) => (a ?? 0) - (b ?? 0))

    if (channelIndices.length === 0) {
      toast.error('Không tìm thấy thông tin kênh')
      return
    }

    setIsDownloading(true)
    setIsChannelCycling(true)
    stopCyclingRef.current = false // Reset stop flag when starting new cycle
    cycleChannelListRef.current = scannedVideos
    setCycleChannelList(scannedVideos)
    cycleCurrentChannelIndexRef.current = 0
    setCycleCurrentChannelIndex(0)
    setCycleTotalVideos(scannedVideos.length)
    setCycleCompletedVideos(0)
    setChannelFilter(null)

    toast.info(`Bắt đầu tải ${channelIndices.length} kênh...`)
    processNextChannelInCycle()
  }

  // Download filtered videos (by view count threshold ±30%)
  const handleDownloadFiltered = (threshold: number) => {
    if (!outputDir) {
      toast.error('Vui lòng chọn thư mục lưu file trước')
      return
    }

    const videosToDownload = scannedVideos.filter(v => {
      if (v.viewCount === undefined || v.viewCount <= 0) return false
      return v.viewCount >= threshold
    })

    if (videosToDownload.length === 0) {
      toast.warning(`Không có video nào xấp xỉ ${threshold.toLocaleString()} view (±30%)`)
      return
    }

    // Tạm thời replace scannedVideos để chỉ tải video đã lọc
    const originalScannedVideos = scannedVideos
    setScannedVideos(videosToDownload)
    hasScannedVideosRef.current = true

    setIsDownloading(true)
    setIsChannelCycling(true)
    stopCyclingRef.current = false
    cycleChannelListRef.current = videosToDownload
    setCycleChannelList(videosToDownload)
    cycleCurrentChannelIndexRef.current = 0
    setCycleCurrentChannelIndex(0)
    setCycleTotalVideos(videosToDownload.length)
    setCycleCompletedVideos(0)
    setChannelFilter(null)
    setViewFilter(null)

    toast.info(`Bắt đầu tải ${videosToDownload.length} video xấp xỉ ${threshold.toLocaleString()} view...`)
    processNextChannelInCycle()
  }

  // Auto-advance: process next channel in cycle
  const processNextChannelInCycle = async () => {
    // Check if stopped
    if (stopCyclingRef.current) {
      setIsChannelCycling(false)
      setIsDownloading(false)
      // Đặt lại trạng thái thành pending (vì chưa tải thực sự)
      setDownloads(prev => prev.map(item =>
        item.status === 'downloading'
          ? { ...item, status: 'pending', progress: 0 }
          : item
      ))
      toast.warning('Đã dừng tất cả')
      return
    }

    // Get fresh values from refs
    const allVideos = cycleChannelListRef.current
    const currentIndex = cycleCurrentChannelIndexRef.current

    const channelIndices = [...new Set(
      allVideos.map(v => v.channelIndex).filter((x): x is number => x !== undefined)
    )].sort((a, b) => (a ?? 0) - (b ?? 0))

    // Check if all channels are done
    if (currentIndex >= channelIndices.length) {
      setIsChannelCycling(false)
      setIsDownloading(false)
      toast.success(`Hoàn thành tất cả ${channelIndices.length} kênh!`)
      playCompletionSound()
      return
    }

    const currentChannelIdx = channelIndices[currentIndex]
    const channelVideos = allVideos.filter(v => v.channelIndex === currentChannelIdx)
    const currentChannelUrl = channelVideos[0]?.channelUrl || `Kênh ${currentChannelIdx}`

    setCycleStatus(`Đang tải kênh ${currentIndex + 1}/${channelIndices.length}: ${truncateUrl(currentChannelUrl)}`)
    setChannelFilter(currentChannelIdx)

    if (channelVideos.length === 0) {
      // Skip to next channel
      cycleCurrentChannelIndexRef.current = currentIndex + 1
      setCycleCurrentChannelIndex(currentIndex + 1)
      setTimeout(() => processNextChannelInCycle(), 500)
      return
    }

    // Tạo/lấy folder đích cho kênh (hỗ trợ 1 thư mục chung hoặc thư mục riêng theo từng dòng)
    const channelFolder = await resolveTargetDirForChannel(currentChannelUrl, currentChannelIdx)
    if (!channelFolder) {
      toast.error('Không thể tạo thư mục kênh')
      cycleCurrentChannelIndexRef.current = currentIndex + 1
      setCycleCurrentChannelIndex(currentIndex + 1)
      setTimeout(() => processNextChannelInCycle(), 500)
      return
    }

    // Nếu người dùng cấu hình nhiều thư mục Session riêng cho từng kênh, chuyển active SessionDir sang đúng dòng của kênh này
    if (hasMultipleSessionDirs()) {
      const chSessionDir = getSessionDirForChannel(currentChannelIdx)
      if (chSessionDir) {
        try {
          await VideoEditorAPI.SetActiveSessionDirectory(chSessionDir, true)
          await WailsApp.InitSessionCSVWrapper(chSessionDir)
          await WailsApp.AddVideosToSession(
            channelVideos.map((v) => ({
              channelURL: currentChannelUrl,
              platform: v.platform || getDomain(v.url),
              username: getUsernameFromUrl(currentChannelUrl),
              videoURL: v.url,
              title: v.title ?? '',
              viewCount: String(v.viewCount ?? 0),
            }))
          )
        } catch (e) {
          console.error('Per-channel session switch error:', e)
        }
      }
    }

    setDownloads(channelVideos.map(v => ({ ...v, status: 'downloading' as const })))
    setIsDownloading(true)

    const urls = channelVideos.map(v => v.url)

    try {
      // Tải vào folder kênh đã tạo
      const result = await WailsApp.StartBatchDownloadWithProgress(urls, channelFolder, quality, threads, currentProgressFile)

      // Kiểm tra stop flag NGAY SAU KHI nhận kết quả, TRƯỚC KHI cập nhật state
      if (stopCyclingRef.current) {
        setIsChannelCycling(false)
        setIsDownloading(false)
        // Đặt lại trạng thái thành pending (vì chưa tải thực sự)
        setDownloads(prev => prev.map(item =>
          item.status === 'downloading'
            ? { ...item, status: 'pending', progress: 0 }
            : item
        ))
        toast.warning('Đã dừng tất cả')
        return
      }

      const successCount = result.filter((item: any) => item.success && item.error !== 'stopped').length

      setCycleCompletedVideos(prev => prev + successCount)

      // Cập nhật session CSV với status từng video
      // Nếu error = "stopped" thì không cập nhật CSV (giữ pending)
      for (const item of result) {
        if (item.error === 'stopped') continue // Bỏ qua video bị dừng
        const status = item.success ? 'success' : 'error'
        const errorMsg = item.error || ''
        try {
          await WailsApp.UpdateVideoStatusInSession(item.url, status, errorMsg)
        } catch (e) {
          console.error('UpdateVideoStatusInSession error:', e)
        }
      }

      // Cập nhật scannedVideos (khi scan)
      setScannedVideos(prev => prev.map(v => {
        if (v.channelIndex !== currentChannelIdx) return v
        const resultItem = result.find((r: any) => r.url === v.url)
        if (resultItem) {
          // Nếu error = "stopped" thì đặt thành pending
          if (resultItem.error === 'stopped') {
            return { ...v, status: 'pending' as const, progress: 0 }
          }
          return { ...v, status: resultItem.success ? 'completed' as const : 'error' as const }
        }
        return v
      }))

      // Cập nhật downloads (khi import) - cập nhật cả những video đang tải
      setDownloads(prev => prev.map(v => {
        const resultItem = result.find((r: any) => r.url === v.url)
        if (resultItem) {
          // Nếu error = "stopped" thì đặt thành pending
          if (resultItem.error === 'stopped') {
            return { ...v, status: 'pending' as const, progress: 0 }
          }
          return { ...v, status: resultItem.success ? 'completed' as const : 'error' as const, progress: resultItem.success ? 100 : 0 }
        }
        // Giữ nguyên video không thuộc kênh hiện tại
        return v
      }))

      // Write channel log file vào folder kênh
      await WailsApp.WriteChannelDownloadLog(currentChannelUrl, channelFolder, result)

      // Thông báo kênh vừa tải xong để hiện nút đưa sang bảng Ghép Shorts
      if (successCount > 0) {
        onChannelDownloaded?.({
          channelUrl: currentChannelUrl,
          folderPath: channelFolder,
          successCount,
        })
      }

      // Move to next channel
      // Kiểm tra stop flag trước khi chuyển kênh
      if (stopCyclingRef.current) {
        setIsChannelCycling(false)
        setIsDownloading(false)
        // Đặt lại trạng thái thành pending (vì chưa tải thực sự)
        setDownloads(prev => prev.map(item =>
          item.status === 'downloading'
            ? { ...item, status: 'pending', progress: 0 }
            : item
        ))
        toast.warning('Đã dừng tất cả')
        return
      }

      const nextChannelIndex = currentIndex + 1
      
      if (nextChannelIndex >= channelIndices.length) {
        // All channels done
        setIsChannelCycling(false)
        setIsDownloading(false)
        
        // Đánh dấu session hoàn thành
        if (currentSession) {
          WailsApp.CompleteSession()
          setCurrentSession(prev => prev ? { ...prev, isCompleted: true, isRunning: false } : null)
        }
        
        toast.success(`Hoàn thành tất cả ${channelIndices.length} kênh!`)
        playCompletionSound()
      } else {
        // Cập nhật session - kênh hiện tại hoàn thành
        if (currentSession) {
          WailsApp.MoveToNextChannel()
          setCurrentSession(prev => prev ? { ...prev, currentIndex: nextChannelIndex } : null)
        }
        
        // Continue with next channel
        cycleCurrentChannelIndexRef.current = nextChannelIndex
        setCycleCurrentChannelIndex(nextChannelIndex)
        setTimeout(() => processNextChannelInCycle(), 1500)
      }
    } catch (err) {
      console.error('Download error:', err)

      // Kiểm tra stop flag trước khi xử lý error
      if (stopCyclingRef.current) {
        setIsChannelCycling(false)
        setIsDownloading(false)
        // Đặt lại trạng thái thành pending (vì chưa tải thực sự)
        setDownloads(prev => prev.map(item =>
          item.status === 'downloading'
            ? { ...item, status: 'pending', progress: 0 }
            : item
        ))
        toast.warning('Đã dừng tất cả')
        return
      }

      // Still write log on error
      await WailsApp.WriteChannelDownloadLog(currentChannelUrl, outputDir, urls.map((u: string) => ({ url: u, success: false, error: String(err) })))
      
      // Cập nhật downloads với error status
      setDownloads(prev => prev.map(v => {
        if (v.channelIndex !== currentChannelIdx) return v
        return { ...v, status: 'error' as const, progress: 0 }
      }))
      
      // Cập nhật session - kênh hiện tại thất bại
      if (currentSession) {
        WailsApp.MoveToNextChannel()
        setCurrentSession(prev => prev ? { ...prev, currentIndex: currentIndex + 1 } : null)
      }
      
      // Move to next channel even on error
      const nextChannelIndex = currentIndex + 1
      
      if (nextChannelIndex >= channelIndices.length) {
        setIsChannelCycling(false)
        setIsDownloading(false)
        
        if (currentSession) {
          WailsApp.CompleteSession()
          setCurrentSession(prev => prev ? { ...prev, isCompleted: true, isRunning: false } : null)
        }
        
        toast.success(`Hoàn thành tất cả ${channelIndices.length} kênh!`)
        playCompletionSound()
      } else {
        cycleCurrentChannelIndexRef.current = nextChannelIndex
        setCycleCurrentChannelIndex(nextChannelIndex)
        setTimeout(() => processNextChannelInCycle(), 1500)
      }
    }
  }

  const handleClearCompleted = () => {
    const count = downloads.filter(item => item.status === 'completed').length
    setDownloads(prev => prev.filter(item => item.status !== 'completed'))
    if (scannedVideos.length > 0) {
      setScannedVideos(prev => prev.filter(item => item.status !== 'completed'))
    }
    if (count > 0) {
      toast.info(`Đã xóa ${count} video đã hoàn thành`)
    }
  }

  const handleClearPending = () => {
    const pendingList = hasScannedVideos ? scannedVideos : downloads
    const pendingCount = pendingList.filter(item => item.status === 'pending').length
    
    if (hasScannedVideos) {
      setScannedVideos(prev => prev.filter(item => item.status !== 'pending'))
    } else {
      setDownloads(prev => prev.filter(item => item.status !== 'pending'))
    }
    
    if (pendingCount > 0) {
      toast.info(`Đã xóa ${pendingCount} video đang chờ`)
    }
  }

  const handleClearAll = () => {
    const totalCount = hasScannedVideos ? scannedVideos.length : downloads.length
    setDownloads([])
    setHasScannedVideos(false)
    hasScannedVideosRef.current = false
    setScannedVideos([])
    
    // Xóa session
    WailsApp.ClearSession()
    setCurrentSession(null)
    setIsChannelCycling(false)
    
    // Reset retry selection
    setSelectedForRetry(new Set())
    setSelectAllCompleted(false)
    
    if (totalCount > 0) {
      toast.info(`Đã xóa ${totalCount} video`)
    }
  }

  // Update handlers
  const handleCheckUpdate = async () => {
    setUpdateStatus('checking')
    setUpdateError('')
    try {
      const info = await WailsApp.CheckForUpdate()
      setUpdateInfo({current: info.current, latest: info.latest})
      if (info.hasUpdate) {
        setUpdateStatus('available')
      } else {
        setUpdateStatus('idle')
        toast.success('Bạn đang dùng phiên bản mới nhất')
      }
    } catch (e: any) {
      setUpdateStatus('error')
      setUpdateError(e?.message || 'Không thể kiểm tra cập nhật')
      toast.error('Không thể kiểm tra cập nhật: ' + (e?.message || ''))
    }
  }

  const handleDownloadUpdate = async () => {
    setUpdateStatus('downloading')
    setUpdateError('')
    try {
      await WailsApp.DownloadUpdate('')
      setUpdateStatus('installing')
    } catch (e: any) {
      setUpdateStatus('error')
      setUpdateError(e?.message || 'Cập nhật thất bại')
      toast.error('Cập nhật thất bại: ' + (e?.message || ''))
    }
  }

  // Handle retry selected videos (completed or error)
  const handleRetrySelected = () => {
    const selected = selectedForRetry
    if (selected.size === 0) {
      toast.warning('Chưa chọn video nào để tải lại')
      return
    }

    // Get videos to retry
    const videosToRetry = (hasScannedVideos ? scannedVideos : downloads).filter(v => selected.has(v.id))
    
    // Update status to pending
    const updateList = (list: DownloadItem[]) => list.map(item =>
      selected.has(item.id)
        ? { ...item, status: 'pending' as const, progress: 0, error: undefined }
        : item
    )

    if (hasScannedVideos) {
      setScannedVideos(updateList)
    }
    setDownloads(updateList)
    
    // Clear selection
    setSelectedForRetry(new Set())
    setSelectAllCompleted(false)
    
    toast.info(`Đã thêm ${selected.size} video vào danh sách chờ tải lại`)
  }

  // Download all filtered videos
  const handleDownloadFilteredAll = () => {
    if (!outputDir) {
      toast.error('Vui lòng chọn thư mục lưu Video')
      return
    }
    if (!sessionDir) {
      toast.error('Vui lòng chọn thư mục lưu File Session')
      return
    }
    if (filteredVideoList.length === 0) {
      toast.warning('Không có video nào trong danh sách lọc')
      return
    }
    const pendingFiltered = filteredVideoList.filter(v => v.status === 'pending' || v.status === 'stopped')
    if (pendingFiltered.length === 0) {
      toast.warning('Không có video nào đang chờ trong danh sách lọc')
      return
    }

    // Mark filtered pending items as downloading
    const updateList = (list: DownloadItem[]) => list.map(item =>
      pendingFiltered.some(f => f.id === item.id)
        ? { ...item, progress: 0, status: 'downloading' as const }
        : item
    )
    if (hasScannedVideos) setScannedVideos(updateList)
    setDownloads(updateList)

    setIsDownloading(true)
    toast.info(`Bắt đầu tải ${pendingFiltered.length} video đã lọc`)

    // Tải theo từng kênh: mỗi channelUrl có folder riêng để video được tổ chức theo kênh
    ;(async () => {
      try {
        await WailsApp.InitSessionCSVWrapper(sessionDir)

        // Group theo channelUrl — video không có channelUrl gom vào nhóm 'unknown'
        const groups = new Map<string, DownloadItem[]>()
        for (const item of pendingFiltered) {
          const key = item.channelUrl || 'unknown'
          if (!groups.has(key)) groups.set(key, [])
          groups.get(key)!.push(item)
        }

        let totalSuccess = 0
        let totalStopped = 0
        let totalFailed = 0
        const allFinishedIds = new Set(pendingFiltered.map(f => f.id))
        const channelFolders: string[] = []

        for (const [channelUrl, items] of groups) {
          // Lấy thư mục đích cho kênh (1 dòng chung hoặc nhiều dòng theo thứ tự kênh)
          const chIdx = items[0]?.channelIndex || 1
          let targetDir = getVideoDirForChannel(chIdx)
          if (channelUrl !== 'unknown') {
            const channelFolder = await resolveTargetDirForChannel(channelUrl, chIdx)
            if (channelFolder) {
              targetDir = channelFolder
              channelFolders.push(channelFolder)
            } else {
              console.warn(`[DOWNLOAD FILTERED ALL] Không thể tạo folder cho kênh ${channelUrl}`)
            }
          }

          if (hasMultipleSessionDirs()) {
            const chSessionDir = getSessionDirForChannel(chIdx)
            if (chSessionDir) {
              try {
                await VideoEditorAPI.SetActiveSessionDirectory(chSessionDir, true)
                await WailsApp.InitSessionCSVWrapper(chSessionDir)
                await WailsApp.AddVideosToSession(
                  items.map((v) => ({
                    channelURL: channelUrl === 'unknown' ? targetDir : channelUrl,
                    platform: v.platform || getDomain(v.url),
                    username: getUsernameFromUrl(channelUrl === 'unknown' ? '' : channelUrl),
                    videoURL: v.url,
                    title: v.title ?? '',
                    viewCount: String(v.viewCount ?? 0),
                  }))
                )
              } catch (e) {
                console.error('Per-channel session switch error:', e)
              }
            }
          }

          // Mark items as downloading
          const ids = new Set(items.map(i => i.id))
          const markDownloading = (list: DownloadItem[]) => list.map(item =>
            ids.has(item.id) ? { ...item, progress: 0, status: 'downloading' as const } : item
          )
          if (hasScannedVideos) setScannedVideos(markDownloading)
          setDownloads(markDownloading)

          // TikTok trước, các nền tảng khác sau (giống flow cũ)
          const pendingUrls = [
            ...items.filter(i => i.platform === 'TikTok').map(i => i.url),
            ...items.filter(i => i.platform !== 'TikTok').map(i => i.url)
          ]

          const result = await WailsApp.StartBatchDownloadWithProgress(
            pendingUrls, targetDir, quality, threads, currentProgressFile
          )

          const successCount = result.filter((item: any) => item.success && item.error !== 'stopped').length
          const stoppedCount = result.filter((item: any) => item.error === 'stopped').length
          const failedCount = result.length - successCount - stoppedCount
          totalSuccess += successCount
          totalStopped += stoppedCount
          totalFailed += failedCount

          // Cập nhật session CSV
          for (const item of result) {
            if (item.error === 'stopped') continue
            const status = item.success ? 'success' : 'error'
            const errorMsg = item.error || ''
            try {
              await WailsApp.UpdateVideoStatusInSession(item.url, status, errorMsg)
            } catch (e) {
              console.error('UpdateVideoStatusInSession error:', e)
            }
          }

          // Write channel log
          if (channelUrl !== 'unknown') {
            try {
              await WailsApp.WriteChannelDownloadLog(channelUrl, targetDir, result)
            } catch (e) {
              console.error('WriteChannelDownloadLog error:', e)
            }
          }

          if (successCount > 0 && targetDir) {
            onChannelDownloaded?.({
              channelUrl: channelUrl === 'unknown' ? targetDir : channelUrl,
              folderPath: targetDir,
              successCount,
            })
          }
        }

        const finishList = (list: DownloadItem[]) => list.map(item => {
          if (!allFinishedIds.has(item.id)) return item
          // Lấy item tương ứng từ pendingFiltered và check trạng thái final
          const src = pendingFiltered.find(f => f.id === item.id)
          if (!src) return item
          // Dựa trên url, tìm xem đã từng được result trả về 'stopped' chưa
          // (Nếu tất cả group đều chạy xong thì giữ nguyên từ backend xử lý)
          return { ...item, status: 'completed' as const, progress: 100 }
        })
        if (hasScannedVideos) setScannedVideos(finishList)
        setDownloads(finishList)

        setIsDownloading(false)
        if (totalFailed === 0 && totalStopped === 0) {
          toast.success(`Hoàn thành tải ${totalSuccess} video!`)
          playCompletionSound()
        } else if (totalSuccess > 0) {
          toast.info(`Tải xong: ${totalSuccess}, Thất bại: ${totalFailed}, Dừng: ${totalStopped}`)
        } else {
          toast.error(`Tất cả thất bại (${totalFailed})`)
        }
      } catch (err) {
        console.error('[DOWNLOAD FILTERED ALL] Lỗi:', err)
        setIsDownloading(false)
        const resetList = (list: DownloadItem[]) => list.map(item =>
          pendingFiltered.some(f => f.id === item.id)
            ? { ...item, status: 'pending' as const, progress: 0 }
            : item
        )
        if (hasScannedVideos) setScannedVideos(resetList)
        setDownloads(resetList)
        toast.error(`Lỗi khi tải: ${err}`)
      }
    })()
  }

  // Delete all filtered videos
  const handleDeleteFilteredAll = () => {
    if (filteredVideoList.length === 0) {
      toast.warning('Không có video nào trong danh sách lọc')
      return
    }
    const filteredIds = new Set(filteredVideoList.map(v => v.id))
    if (hasScannedVideos) {
      setScannedVideos(prev => prev.filter(v => !filteredIds.has(v.id)))
    }
    setDownloads(prev => prev.filter(v => !filteredIds.has(v.id)))
    toast.info(`Đã xóa ${filteredVideoList.length} video khỏi danh sách lọc`)
  }

  // Retry all filtered videos (completed/error -> pending)
  const handleRetryFilteredAll = () => {
    if (!outputDir) {
      toast.error('Vui lòng chọn thư mục lưu Video')
      return
    }
    if (!sessionDir) {
      toast.error('Vui lòng chọn thư mục lưu File Session')
      return
    }
    if (filteredVideoList.length === 0) {
      toast.warning('Không có video nào trong danh sách lọc')
      return
    }
    const retryable = filteredVideoList.filter(v =>
      v.status === 'completed' || v.status === 'error' || v.status === 'stopped'
    )
    if (retryable.length === 0) {
      toast.warning('Không có video nào có thể tải lại trong danh sách lọc')
      return
    }

    // Mark retryable items as downloading
    const updateList = (list: DownloadItem[]) => list.map(item =>
      retryable.some(r => r.id === item.id)
        ? { ...item, status: 'downloading' as const, progress: 0, error: undefined }
        : item
    )
    if (hasScannedVideos) setScannedVideos(updateList)
    setDownloads(updateList)
    setSelectedForRetry(new Set())
    setSelectAllCompleted(false)

    setIsDownloading(true)
    toast.info(`Bắt đầu tải lại ${retryable.length} video đã lọc`)

    // Tải theo từng kênh: mỗi channelUrl có folder riêng
    ;(async () => {
      try {
        await WailsApp.InitSessionCSVWrapper(sessionDir)

        // Group theo channelUrl
        const groups = new Map<string, DownloadItem[]>()
        for (const item of retryable) {
          const key = item.channelUrl || 'unknown'
          if (!groups.has(key)) groups.set(key, [])
          groups.get(key)!.push(item)
        }

        let totalSuccess = 0
        let totalStopped = 0
        let totalFailed = 0
        const allFinishedIds = new Set(retryable.map(r => r.id))

        for (const [channelUrl, items] of groups) {
          const chIdx = items[0]?.channelIndex || 1
          let targetDir = getVideoDirForChannel(chIdx)
          if (channelUrl !== 'unknown') {
            const channelFolder = await resolveTargetDirForChannel(channelUrl, chIdx)
            if (channelFolder) {
              targetDir = channelFolder
            } else {
              console.warn(`[RETRY FILTERED ALL] Không thể tạo folder cho kênh ${channelUrl}`)
            }
          }

          if (hasMultipleSessionDirs()) {
            const chSessionDir = getSessionDirForChannel(chIdx)
            if (chSessionDir) {
              try {
                await VideoEditorAPI.SetActiveSessionDirectory(chSessionDir, true)
                await WailsApp.InitSessionCSVWrapper(chSessionDir)
                await WailsApp.AddVideosToSession(
                  items.map((v) => ({
                    channelURL: channelUrl === 'unknown' ? targetDir : channelUrl,
                    platform: v.platform || getDomain(v.url),
                    username: getUsernameFromUrl(channelUrl === 'unknown' ? '' : channelUrl),
                    videoURL: v.url,
                    title: v.title ?? '',
                    viewCount: String(v.viewCount ?? 0),
                  }))
                )
              } catch (e) {
                console.error('Per-channel session switch error:', e)
              }
            }
          }

          const ids = new Set(items.map(i => i.id))
          const markDownloading = (list: DownloadItem[]) => list.map(item =>
            ids.has(item.id) ? { ...item, status: 'downloading' as const, progress: 0, error: undefined } : item
          )
          if (hasScannedVideos) setScannedVideos(markDownloading)
          setDownloads(markDownloading)

          const retryUrls = [
            ...items.filter(i => i.platform === 'TikTok').map(i => i.url),
            ...items.filter(i => i.platform !== 'TikTok').map(i => i.url)
          ]

          const result = await WailsApp.StartBatchDownloadWithProgress(
            retryUrls, targetDir, quality, threads, currentProgressFile
          )

          const successCount = result.filter((item: any) => item.success && item.error !== 'stopped').length
          const stoppedCount = result.filter((item: any) => item.error === 'stopped').length
          const failedCount = result.length - successCount - stoppedCount
          totalSuccess += successCount
          totalStopped += stoppedCount
          totalFailed += failedCount

          if (channelUrl !== 'unknown') {
            try {
              await WailsApp.WriteChannelDownloadLog(channelUrl, targetDir, result)
            } catch (e) {
              console.error('WriteChannelDownloadLog error:', e)
            }
          }

          if (successCount > 0 && targetDir) {
            onChannelDownloaded?.({
              channelUrl: channelUrl === 'unknown' ? targetDir : channelUrl,
              folderPath: targetDir,
              successCount,
            })
          }
        }

        const finishList = (list: DownloadItem[]) => list.map(item => {
          if (!allFinishedIds.has(item.id)) return item
          return { ...item, status: 'completed' as const, progress: 100 }
        })
        if (hasScannedVideos) setScannedVideos(finishList)
        setDownloads(finishList)

        setIsDownloading(false)
        if (totalFailed === 0 && totalStopped === 0) {
          toast.success(`Hoàn thành tải lại ${totalSuccess} video!`)
          playCompletionSound()
        } else if (totalSuccess > 0) {
          toast.info(`Tải xong: ${totalSuccess}, Thất bại: ${totalFailed}, Dừng: ${totalStopped}`)
        } else {
          toast.error(`Tất cả thất bại (${totalFailed})`)
        }
      } catch (err) {
        console.error('[RETRY FILTERED ALL] Lỗi:', err)
        setIsDownloading(false)
        const resetList = (list: DownloadItem[]) => list.map(item =>
          retryable.some(r => r.id === item.id)
            ? { ...item, status: 'pending' as const, progress: 0 }
            : item
        )
        if (hasScannedVideos) setScannedVideos(resetList)
        setDownloads(resetList)
        toast.error(`Lỗi khi tải lại: ${err}`)
      }
    })()
  }

  // Get video list - moved up for use in handleSelectAllCompleted
  const getVideoList = () => hasScannedVideos ? scannedVideos : downloads

  const getFilteredVideoList = () => {
    const list = getVideoList()
    let filtered = channelFilter !== null
      ? list.filter(v => v.channelIndex === channelFilter)
      : list

    if (statusFilter !== 'all') {
      filtered = filtered.filter(v => v.status === statusFilter)
    }

    if (viewFilter !== null && viewFilter > 0) {
      filtered = filtered.filter(v =>
        v.viewCount !== undefined && v.viewCount > 0 && v.viewCount >= viewFilter
      )
    }

    return filtered
  }

  // Handle select all completed/error videos
  const handleSelectAllCompleted = (checked: boolean) => {
    setSelectAllCompleted(checked)
    const targetStatuses = ['completed', 'error']
    // Sử dụng danh sách ĐÃ LỌC (filtered) thay vì danh sách gốc
    const filteredList = getFilteredVideoList()

    if (checked) {
      const newSelection = new Set(
        filteredList.filter(v => targetStatuses.includes(v.status)).map(v => v.id)
      )
      setSelectedForRetry(newSelection)
    } else {
      setSelectedForRetry(new Set())
    }
  }

  // Handle individual video selection toggle
  const handleToggleRetrySelection = (id: number) => {
    setSelectedForRetry(prev => {
      const newSet = new Set(prev)
      if (newSet.has(id)) {
        newSet.delete(id)
      } else {
        newSet.add(id)
      }
      // Update selectAllCompleted state - use filtered list for consistency
      const targetIds = new Set(
        getFilteredVideoList().filter(v => ['completed', 'error'].includes(v.status)).map(v => v.id)
      )
      setSelectAllCompleted(targetIds.size > 0 && [...targetIds].every(id => newSet.has(id)))
      return newSet
    })
  }

  const handleRemoveItem = (id: number) => {
    if (hasScannedVideos) {
      setScannedVideos(prev => prev.filter(item => item.id !== id))
    } else {
      setDownloads(prev => prev.filter(item => item.id !== id))
    }
  }

  const handleMoveUp = (index: number) => {
    if (index === 0) return
    if (hasScannedVideos) {
      setScannedVideos(prev => {
        const newList = [...prev]
        ;[newList[index - 1], newList[index]] = [newList[index], newList[index - 1]]
        return newList
      })
    } else {
      setDownloads(prev => {
        const newList = [...prev]
        ;[newList[index - 1], newList[index]] = [newList[index], newList[index - 1]]
        return newList
      })
    }
  }

  const handleMoveDown = (index: number) => {
    if (hasScannedVideos) {
      setScannedVideos(prev => {
        if (index === prev.length - 1) return prev
        const newList = [...prev]
        ;[newList[index], newList[index + 1]] = [newList[index + 1], newList[index]]
        return newList
      })
    } else {
      setDownloads(prev => {
        if (index === prev.length - 1) return prev
        const newList = [...prev]
        ;[newList[index], newList[index + 1]] = [newList[index + 1], newList[index]]
        return newList
      })
    }
  }

  const handleStopAll = async () => {
    try {
      await WailsApp.StopDownload()
    } catch (e) {
      console.error('StopDownload error:', e)
    }
    stopCyclingRef.current = true
    setIsDownloading(false)
    setIsChannelCycling(false)

    // Cập nhật trạng thái session - chuyển downloading -> pending trên file CSV đang dùng
    const activeList = hasScannedVideos ? scannedVideos : downloads
    if (activeList.length > 0) {
      try {
        const videosToUpdate = activeList.map(v => ({
          url: v.url,
          status: v.status === 'downloading' ? 'pending' : v.status
        }))
        await WailsApp.UpdateBatchVideoStatus(videosToUpdate)
      } catch (e) {
        console.error('UpdateBatchVideoStatus error:', e)
      }
    }

    // Đặt lại trạng thái downloading -> pending trên danh sách đang active
    if (hasScannedVideos) {
      setScannedVideos(prev => prev.map(item =>
        item.status === 'downloading'
          ? { ...item, status: 'pending', progress: 0 }
          : item
      ))
    }
    setDownloads(prev => prev.map(item =>
      item.status === 'downloading'
        ? { ...item, status: 'pending', progress: 0 }
        : item
    ))
    toast.warning('Đã dừng tất cả và lưu trạng thái')
  }

  // Bắt đầu channel cycling từ downloads (dùng khi import session)
  const startChannelCyclingFromDownloads = async (pendingItems: DownloadItem[], channelIndices: number[]) => {
    // Khởi tạo file Session trước khi bắt đầu tải
    try {
      const sessionResult = await WailsApp.InitSessionCSVWrapper(sessionDir)
      if (sessionResult) {
        console.log('[SESSION] Đã khởi tạo file Session:', sessionResult)
      }
    } catch (err) {
      console.error('[SESSION] Lỗi khởi tạo file Session:', err)
    }

    setIsDownloading(true)
    setIsChannelCycling(true)
    stopCyclingRef.current = false // Reset stop flag when starting new cycle
    cycleChannelListRef.current = pendingItems // Dùng pendingItems thay vì scannedVideos
    setCycleChannelList(pendingItems)
    cycleCurrentChannelIndexRef.current = 0
    setCycleCurrentChannelIndex(0)
    setCycleTotalVideos(pendingItems.length)
    setCycleCompletedVideos(0)
    setChannelFilter(null)

    toast.info(`Bắt đầu tải ${channelIndices.length} kênh...`)
    processNextChannelInCycle()
  }

  const handleStartDownload = async () => {
    // Validate: Kiểm tra cả thư mục Video và thư mục Session
    if (!outputDir) {
      toast.error('Vui lòng chọn thư mục lưu Video')
      return
    }

    const videoList = viewFilter !== null && viewFilter > 0
      ? scannedVideos.filter(v => v.viewCount !== undefined && v.viewCount >= viewFilter)
      : (hasScannedVideos ? scannedVideos : downloads)
    if (videoList.length === 0) {
      toast.error('Vui lòng thêm ít nhất một link video')
      return
    }

    const pendingItems = videoList.filter(item => item.status === 'pending' || item.status === 'stopped')
    if (pendingItems.length === 0) {
      toast.error('Không có video nào đang chờ')
      return
    }

    // Kiểm tra số kênh - nếu có nhiều kênh thì dùng channel cycling
    const channelIndices = [...new Set(
      pendingItems.map(v => v.channelIndex).filter((x): x is number => x !== undefined)
    )].sort((a, b) => (a ?? 0) - (b ?? 0))

    // Chỉ bắt buộc chọn Session khi tải theo channel cycling (nhiều kênh)
    if (channelIndices.length > 1 && !sessionDir) {
      toast.error('Vui lòng chọn thư mục lưu File Session')
      return
    }

    console.log('[START DOWNLOAD] Phát hiện', channelIndices.length, 'kênh:', channelIndices)

    if (channelIndices.length > 1) {
      // Nhiều kênh - dùng channel cycling như khi scan
      console.log('[START DOWNLOAD] Chạy channel cycling với', channelIndices.length, 'kênh')
      startChannelCyclingFromDownloads(pendingItems, channelIndices)
      return
    }

    // Một kênh hoặc không có channel - dùng batch bình thường
    const pendingUrls = [
      ...pendingItems.filter(i => i.platform === 'TikTok').map(i => i.url),
      ...pendingItems.filter(i => i.platform !== 'TikTok').map(i => i.url)
    ]

    // Nếu chỉ có 1 kênh thì lấy thư mục tương ứng theo dòng kênh
    const singleChannelIdx = channelIndices.length === 1 ? channelIndices[0] : 1
    let downloadTargetDir = getVideoDirForChannel(singleChannelIdx)
    const singleChannelUrl = channelIndices.length === 1 && pendingItems[0]?.channelUrl
    if (singleChannelUrl) {
      try {
        const channelFolder = await resolveTargetDirForChannel(singleChannelUrl, singleChannelIdx)
        if (channelFolder) {
          downloadTargetDir = channelFolder
        } else {
          console.warn('[START DOWNLOAD] Không thể tạo folder cho kênh, dùng outputDir')
        }
      } catch (e) {
        console.error('[START DOWNLOAD] CreateChannelFolder error:', e)
      }
    }

    // Update status to downloading
    if (hasScannedVideos) {
      setScannedVideos(prev => prev.map(item =>
        item.status === 'pending' || item.status === 'stopped'
          ? { ...item, progress: 0, status: 'downloading' as const }
          : item
      ))
      const itemsToAdd = videoList.filter(item => item.status === 'pending' || item.status === 'stopped')
      setDownloads(itemsToAdd.map(item => ({ ...item, status: 'downloading' as const })))
    } else {
      setDownloads(prev => prev.map(item =>
        item.status === 'pending' || item.status === 'stopped'
          ? { ...item, progress: 0, status: 'downloading' as const }
          : item
      ))
    }

    setIsDownloading(true)
    toast.info(`Bắt đầu tải ${pendingUrls.length} video`)

    try {
      // Chỉ khởi tạo file Session khi tải theo channel cycling (nhiều kênh).
      // Tải nhanh (quick-add, 1 kênh) không cần file phiên.
      if (channelIndices.length > 1) {
        const sessionResult = await WailsApp.InitSessionCSVWrapper(sessionDir)
        if (sessionResult) {
          console.log('[SESSION] Đã khởi tạo file Session:', sessionResult)
        }
      }

      // Use StartBatchDownloadWithProgress to update progress file
      const result = await WailsApp.StartBatchDownloadWithProgress(pendingUrls, downloadTargetDir, quality, threads, currentProgressFile)
      // Đếm thành công thực sự (không phải video bị dừng)
      const successCount = result.filter((item: any) => item.success && item.error !== 'stopped').length
      const stoppedCount = result.filter((item: any) => item.error === 'stopped').length
      const failedCount = result.length - successCount - stoppedCount

      // Cập nhật scannedVideos với results
      if (hasScannedVideos) {
        setScannedVideos(prev => prev.map(item => {
          if (item.status !== 'downloading') return item
          const resultItem = result.find((r: any) => r.url === item.url)
          if (resultItem) {
            // Nếu error = "stopped" thì đặt thành pending
            if (resultItem.error === 'stopped') {
              return { ...item, status: 'pending' as const, progress: 0 }
            }
            if (resultItem.success) {
              return { ...item, status: 'completed' as const, progress: 100 }
            }
            return { ...item, status: 'error' as const, error: resultItem.error }
          }
          return item
        }))
      }

      // Cập nhật downloads với results
      setDownloads(prev => prev.map(item => {
        if (item.status !== 'downloading') return item
        const resultItem = result.find((r: any) => r.url === item.url)
        if (resultItem) {
          // Nếu error = "stopped" thì đặt thành pending
          if (resultItem.error === 'stopped') {
            return { ...item, status: 'pending' as const, progress: 0 }
          }
          if (resultItem.success) {
            return { ...item, status: 'completed' as const, progress: 100 }
          }
          return { ...item, status: 'error' as const, error: resultItem.error }
        }
        return item
      }))

      if (isChannelCycling) {
        setCycleCompletedVideos(prev => prev + successCount)
      }

      toast.success(`Đã hoàn thành batch: ${successCount}/${result.length} video${failedCount > 0 ? `, lỗi ${failedCount}` : ''}${stoppedCount > 0 ? `, dừng ${stoppedCount}` : ''}`)
      playCompletionSound()

      if (successCount > 0 && downloadTargetDir) {
        onChannelDownloaded?.({
          channelUrl: typeof singleChannelUrl === 'string' && singleChannelUrl ? singleChannelUrl : downloadTargetDir,
          folderPath: downloadTargetDir,
          successCount,
        })
      }

      // Reset progress file after download completes
      setCurrentProgressFile('')

      if ('Notification' in window && Notification.permission === 'granted') {
        new Notification('Batch Video Downloader', {
          body: `Đã tải xong ${successCount}/${result.length} video`
        })
      }
    } catch (err) {
      console.error('Download error:', err)
      toast.error('Lỗi kết nối: ' + String(err))
      
      // Update scannedVideos with error
      if (hasScannedVideos) {
        setScannedVideos(prev => prev.map(item =>
          item.status === 'downloading'
            ? { ...item, status: 'error' as const, error: String(err) }
            : item
        ))
      }
      
      // Update downloads with error
      setDownloads(prev => prev.map(item =>
        item.status === 'downloading'
          ? { ...item, status: 'error' as const, error: String(err) }
          : item
      ))
    } finally {
      setIsDownloading(false)
    }
  }

  // Computed values - use scannedVideos when hasScannedVideos is true, respect viewFilter
  const videoList = hasScannedVideos
    ? (viewFilter !== null && viewFilter > 0
      ? scannedVideos.filter(v => v.viewCount !== undefined && v.viewCount >= viewFilter)
      : scannedVideos)
    : downloads
  const completedCount = videoList.filter(d => d.status === 'completed').length
  const downloadingCount = videoList.filter(d => d.status === 'downloading').length
  const errorCount = videoList.filter(d => d.status === 'error').length
  const pendingCount = videoList.filter(d => d.status === 'pending').length
  const resumableCount = videoList.filter(d => d.status === 'pending' || d.status === 'stopped').length

  const filteredVideoList = getFilteredVideoList()

  // Reset selection when filter changes
  useEffect(() => {
    setSelectAllCompleted(false)
    setSelectedForRetry(new Set())
  }, [statusFilter, channelFilter, viewFilter])

  // Get unique channel indices for filter dropdown
  const getUniqueChannelIndices = () => {
    // Lấy channel indices từ scannedVideos (khi scan) hoặc downloads (khi import)
    const videoSource = hasScannedVideos ? scannedVideos : downloads
    return [...new Set(
      videoSource.map(v => v.channelIndex).filter((x): x is number => x !== undefined)
    )].sort((a, b) => a - b)
  }

  // Get status counts for filter badges
  const getStatusCounts = () => {
    const list = getVideoList()
    const channelList = channelFilter !== null
      ? list.filter(v => v.channelIndex === channelFilter)
      : list
    
    return {
      all: channelList.length,
      pending: channelList.filter(v => v.status === 'pending').length,
      completed: channelList.filter(v => v.status === 'completed').length,
      error: channelList.filter(v => v.status === 'error').length
    }
  }

  const statusCounts = getStatusCounts()
  const uniqueChannelIndices = getUniqueChannelIndices()

  const getViewCounts = () => {
    const list = getVideoList()
    const channelList = channelFilter !== null
      ? list.filter(v => v.channelIndex === channelFilter)
      : list

    const hasView = channelList.filter(v => v.viewCount !== undefined && v.viewCount > 0).length

    return {
      all: channelList.length,
      hasView
    }
  }
  const viewCounts = getViewCounts()

  return (
    <div className="min-h-screen bg-gradient-to-br from-slate-900 via-slate-800 to-slate-900 text-white">
      <Toaster
        position="bottom-right"
        toastOptions={{
          style: {
            background: '#1e293b',
            color: '#fff',
            border: '1px solid #334155'
          }
        }}
      />

      <input type="file" ref={txtInputRef} onChange={handleLinkFileChange} accept=".txt,.url,.m3u,.m3u8" className="hidden" />

      <div className="max-w-6xl mx-auto p-6 space-y-6">
        {/* Header */}
        <div className="text-center py-4">
          <h1 className="text-4xl font-bold bg-gradient-to-r from-cyan-400 via-blue-500 to-purple-500 bg-clip-text text-transparent">
            MASYS Video Downloader
          </h1>
          <p className="text-slate-400 mt-2">Hỗ trợ YouTube, TikTok, Facebook, Instagram và nhiều hơn</p>
        </div>

        {/* Settings Bar */}
        <SettingsBar
          outputDir={outputDir}
          sessionDir={sessionDir}
          cookiesPath={cookiesPath}
          folderRows={folderRows}
          quality={quality}
          threads={threads}
          isDownloading={isDownloading}
          onOpenFolderModal={() => setFolderModalOpen(true)}
          onSelectCookies={handleSelectCookiesFile}
          onClearCookies={handleClearCookiesFile}
          onQualityChange={setQuality}
          onThreadsChange={(v) => setThreads(Number(v))}
        />

        {/* Combined Multi-Row Video & Session Folder Modal */}
        <DownloadFolderModal
          open={folderModalOpen}
          initialRows={folderRows}
          initialCreateSubfolder={createChannelSubfolder}
          onClose={() => setFolderModalOpen(false)}
          onSave={handleSaveDownloadFolders}
        />

        {/* Import Buttons */}
        <ImportButtons
          isDownloading={isDownloading}
          completedCount={completedCount}
          pendingCount={pendingCount}
          downloadsLength={downloads.length}
          onImportLink={handleImportLink}
          onClearCompleted={handleClearCompleted}
          onClearPending={handleClearPending}
          onClearAll={handleClearAll}
          onImportSession={handleImportSession}
        />

        {/* Channel Section */}
        <ChannelSection
          channels={channels}
          channelsExpanded={channelsExpanded}
          isDownloading={isDownloading}
          isScanningChannel={isScanningChannel}
          isChannelCycling={isChannelCycling}
          cycleCurrentChannelIndex={cycleCurrentChannelIndex}
          cycleChannelListLength={cycleChannelList.length}
          cycleStatus={cycleStatus}
          cycleCompletedVideos={cycleCompletedVideos}
          cycleTotalVideos={cycleTotalVideos}
          hasScannedVideos={hasScannedVideos}
          scannedVideos={scannedVideos}
          onChannelsChange={setChannels}
          onRemoveChannel={(idx) => setChannels(prev => prev.filter((_, i) => i !== idx))}
          onClearAllChannels={() => setChannels([])}
          onStopCycle={handleStopCycle}
          onToggleExpand={() => setChannelsExpanded(!channelsExpanded)}
          onScanChannel={handleScanChannel}
          onStartScannedDownload={handleStartScannedDownload}
          onSessionClick={handleSessionClick}
          pausedSession={pausedSession}
          currentSession={currentSession}
        />

        {/* Downloaded Channels -> Quick Send to Shorts Merger Banner */}
        {downloadedChannelsBanner}

        {/* Quick Add */}
        <QuickAddSection
          isDownloading={isDownloading}
          onAddUrls={handleAddUrls}
        />

        {/* Video List */}
        <VideoListSection
          videoList={getVideoList()}
          filteredList={filteredVideoList}
          hasScannedVideos={hasScannedVideos}
          channelFilter={channelFilter}
          uniqueChannelIndices={uniqueChannelIndices}
          statusFilter={statusFilter}
          statusCounts={statusCounts}
          isDownloading={isDownloading}
          downloadsLength={downloads.length}
          pendingCount={pendingCount}
          downloadingCount={downloadingCount}
          completedCount={completedCount}
          errorCount={errorCount}
          selectedForRetry={selectedForRetry}
          selectAllCompleted={selectAllCompleted}
          selectAllCompletedRef={selectAllCompletedRef}
          onChannelFilterChange={setChannelFilter}
          onStatusFilterChange={setStatusFilter}
          onViewFilterChange={setViewFilter}
          viewFilter={viewFilter}
          viewCounts={viewCounts}
          onRemoveItem={handleRemoveItem}
          onMoveUp={handleMoveUp}
          onMoveDown={handleMoveDown}
          onToggleSelectItem={handleToggleRetrySelection}
          onSelectAllCompleted={handleSelectAllCompleted}
          onRetrySelected={handleRetrySelected}
          onClearSelection={() => {
            setSelectedForRetry(new Set())
            setSelectAllCompleted(false)
          }}
          onDownloadFilteredAll={handleDownloadFilteredAll}
          onDeleteFilteredAll={handleDeleteFilteredAll}
          onRetryFilteredAll={handleRetryFilteredAll}
        />

        {/* Action Buttons */}
        <ActionButtons
          pendingCount={pendingCount}
          filteredPendingCount={filteredVideoList.filter(v => v.status === 'pending').length}
          viewFilter={viewFilter}
          filteredList={filteredVideoList}
          hasScannedVideos={hasScannedVideos}
          isDownloading={isDownloading}
          onClearPending={handleClearPending}
          onStartDownload={handleStartDownload}
          onStopAll={handleStopAll}
          onDownloadFiltered={handleDownloadFiltered}
          onDownloadFilteredAll={handleDownloadFilteredAll}
          onDeleteFilteredAll={handleDeleteFilteredAll}
          onRetryFilteredAll={handleRetryFilteredAll}
        />

        {/* Footer */}
        <div className="border-t border-slate-700 pt-4 mt-2">
          {/* Update Panel */}
          <div className="mb-4 p-4 bg-slate-800/60 rounded-xl">
            <div className="flex items-center justify-between flex-wrap gap-3">
              <div className="flex items-center gap-3">
                <span className="text-slate-400 text-sm">
                  Phiên bản: <span className="text-cyan-400 font-mono">v{updateInfo?.current || '...'}</span>
                </span>
                {updateInfo && updateInfo.latest && updateInfo.latest !== updateInfo.current && (
                  <span className="text-xs bg-amber-500/20 text-amber-400 px-2 py-0.5 rounded-full">
                    Mới: v{updateInfo.latest}
                  </span>
                )}
              </div>

              <div className="flex items-center gap-2">
                {updateStatus === 'idle' && (
                  <button
                    onClick={handleCheckUpdate}
                    className="px-4 py-1.5 bg-slate-700 hover:bg-slate-600 text-sm rounded-lg transition-colors"
                  >
                    Kiểm tra cập nhật
                  </button>
                )}
                {updateStatus === 'checking' && (
                  <span className="text-sm text-cyan-400 flex items-center gap-2">
                    <span className="animate-spin">&#9696;</span> Đang kiểm tra...
                  </span>
                )}
                {updateStatus === 'available' && (
                  <button
                    onClick={handleDownloadUpdate}
                    className="px-4 py-1.5 bg-cyan-600 hover:bg-cyan-500 text-sm rounded-lg transition-colors font-medium"
                  >
                    Cập nhật ngay
                  </button>
                )}
                {(updateStatus === 'downloading' || updateStatus === 'installing') && (
                  <div className="flex items-center gap-3">
                    <div className="w-32 h-2 bg-slate-700 rounded-full overflow-hidden">
                      <div
                        className="h-full bg-cyan-500 transition-all"
                        style={{width: `${updateProgress.percent}%`}}
                      />
                    </div>
                    <span className="text-xs text-slate-400">{updateProgress.percent}%</span>
                  </div>
                )}
                {updateStatus === 'done' && (
                  <span className="text-sm text-green-400">Đã cập nhật! App sẽ khởi động lại.</span>
                )}
                {updateStatus === 'error' && (
                  <div className="flex items-center gap-2">
                    <span className="text-sm text-red-400">{updateError}</span>
                    <button
                      onClick={handleCheckUpdate}
                      className="text-xs text-slate-400 hover:text-white underline"
                    >
                      Thử lại
                    </button>
                  </div>
                )}
              </div>
            </div>
            {updateProgress.status && updateStatus !== 'idle' && updateStatus !== 'available' && (
              <p className="text-xs text-slate-500 mt-2">{updateProgress.status}</p>
            )}
          </div>

          {/* Footer */}
          <div className="text-center text-slate-500 text-sm">
            MASYS Video Downloader • Powered by yt-dlp
          </div>
        </div>
      </div>
    </div>
  )
}

// ============ Sub-Components ============

function SettingsBar({
  outputDir,
  sessionDir,
  cookiesPath,
  folderRows,
  quality,
  threads,
  isDownloading,
  onOpenFolderModal,
  onSelectCookies,
  onClearCookies,
  onQualityChange,
  onThreadsChange
}: {
  outputDir: string
  sessionDir: string
  cookiesPath: string
  folderRows: DownloadFolderRow[]
  quality: string
  threads: number
  isDownloading: boolean
  onOpenFolderModal: () => void
  onSelectCookies: () => void
  onClearCookies: () => void
  onQualityChange: (v: string) => void
  onThreadsChange: (v: string) => void
}) {
  const videoRowCount = folderRows.filter((r) => r.videoDir.trim() !== '').length
  const sessionRowCount = folderRows.filter((r) => r.sessionDir.trim() !== '').length
  const isMultiRow = videoRowCount > 1 || sessionRowCount > 1

  return (
    <div className="bg-slate-800/80 backdrop-blur rounded-2xl p-4 shadow-xl border border-slate-700">
      <div className="flex items-center gap-4 flex-wrap">
        {/* Gộp chung chọn Thư mục lưu Video & Thư mục Session */}
        <div className="flex-1 min-w-[300px]">
          <label className="text-xs text-slate-400 mb-1 block">
            Thư mục lưu Video &amp; File Session
          </label>
          <div className="flex items-center gap-2.5">
            <button
              type="button"
              onClick={onOpenFolderModal}
              disabled={isDownloading}
              className="h-10 px-4 bg-cyan-600 hover:bg-cyan-500 active:scale-95
                         disabled:bg-slate-600 disabled:cursor-not-allowed rounded-lg text-sm font-semibold
                         transition-all inline-flex items-center gap-2 shrink-0 shadow-md shadow-cyan-900/30"
              title="Mở bảng chọn thư mục lưu Video (xanh) & File Session (cam)"
            >
              <span>📂</span>
              <span>Chọn thư mục lưu</span>
            </button>

            <div
              onClick={() => { if (!isDownloading) onOpenFolderModal() }}
              className="flex-1 min-w-0 bg-slate-700/50 border border-slate-600 hover:border-slate-500 rounded-lg px-3 py-2 text-xs cursor-pointer transition-colors"
              title={
                folderRows.length > 0
                  ? folderRows
                      .map((r, i) => `#${i + 1} Video: ${r.videoDir || '(chung)'} | Session: ${r.sessionDir || '(chung)'}`)
                      .join('\n')
                  : 'Bấm để chọn thư mục lưu Video & File Session'
              }
            >
              {!outputDir && !sessionDir ? (
                <span className="text-slate-400">
                  Chưa chọn — bấm để chọn 1 thư mục chung hoặc nhiều dòng theo từng kênh...
                </span>
              ) : isMultiRow ? (
                <div className="flex items-center gap-2 flex-wrap">
                  <span className="px-2 py-0.5 rounded bg-cyan-500/20 text-cyan-300 font-semibold">
                    {videoRowCount} thư mục Video
                  </span>
                  <span className="px-2 py-0.5 rounded bg-amber-500/20 text-amber-300 font-semibold">
                    {sessionRowCount} thư mục Session
                  </span>
                  <span className="text-slate-400">(ánh xạ theo từng kênh)</span>
                </div>
              ) : (
                <div className="flex items-center gap-3 truncate">
                  <span className="truncate text-cyan-200">
                    <strong className="text-cyan-400">Video:</strong> {outputDir || 'Chưa chọn'}
                  </span>
                  {sessionDir && (
                    <span className="truncate text-amber-200">
                      <strong className="text-amber-400">Session:</strong> {sessionDir}
                    </span>
                  )}
                </div>
              )}
            </div>
          </div>
        </div>

        <div className="w-32">
          <label className="text-xs text-slate-400 mb-1 block">Chất lượng</label>
          <select
            value={quality}
            onChange={(e) => onQualityChange(e.target.value)}
            disabled={isDownloading}
            className="w-full bg-slate-700/50 border border-slate-600 rounded-lg px-3 py-2 text-sm
                       focus:outline-none focus:ring-2 focus:ring-cyan-500 disabled:opacity-50 cursor-pointer"
          >
            <option value="best">Tốt nhất</option>
            <option value="1080p">1080p</option>
            <option value="720p">720p</option>
            <option value="480p">480p</option>
          </select>
        </div>

        <div className="w-32">
          <label className="text-xs text-slate-400 mb-1 block">Luồng tải</label>
          <select
            value={threads}
            onChange={(e) => onThreadsChange(e.target.value)}
            disabled={isDownloading}
            className="w-full bg-slate-700/50 border border-slate-600 rounded-lg px-3 py-2 text-sm
                       focus:outline-none focus:ring-2 focus:ring-cyan-500 disabled:opacity-50 cursor-pointer"
          >
            <option value={1}>1 luồng</option>
            <option value={2}>2 luồng</option>
            <option value={3}>3 luồng</option>
            <option value={5}>5 luồng</option>
          </select>
        </div>

        {/* Optional YouTube cookies.txt */}
        <div>
          <label className="text-xs text-slate-400 mb-1 block">Cookies (tùy chọn)</label>
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              onClick={onSelectCookies}
              disabled={isDownloading}
              title={
                cookiesPath
                  ? `Đang dùng: ${cookiesPath}`
                  : 'Chọn file cookies.txt nếu YouTube báo xác minh chống bot khi tải số lượng lớn'
              }
              className={`h-10 px-3 rounded-lg text-xs font-semibold inline-flex items-center gap-1.5 transition-colors disabled:opacity-45 ${
                cookiesPath
                  ? 'bg-emerald-600/85 hover:bg-emerald-500 text-white'
                  : 'bg-slate-700/70 hover:bg-slate-600 border border-slate-600 text-slate-200'
              }`}
            >
              <span>🍪</span>
              <span>{cookiesPath ? 'Đã gắn cookies ✓' : 'cookies.txt'}</span>
            </button>
            {cookiesPath && (
              <button
                type="button"
                onClick={onClearCookies}
                disabled={isDownloading}
                title="Gỡ file cookies.txt"
                className="h-10 w-8 rounded-lg bg-slate-700/70 hover:bg-red-600/80 text-slate-300 hover:text-white text-xs transition-colors disabled:opacity-45"
              >
                ✕
              </button>
            )}
          </div>
        </div>
      </div>
    </div>
  )
}

function ImportButtons({
  isDownloading,
  completedCount,
  pendingCount,
  downloadsLength,
  onImportLink,
  onClearCompleted,
  onClearPending,
  onClearAll,
  onImportSession
}: {
  isDownloading: boolean
  completedCount: number
  pendingCount: number
  downloadsLength: number
  onImportLink: () => void
  onClearCompleted: () => void
  onClearPending: () => void
  onClearAll: () => void
  onImportSession: () => void
}) {
  return (
    <div className="flex gap-3 flex-wrap">
      <button
        onClick={onImportLink}
        disabled={isDownloading}
        className="px-4 py-2.5 bg-emerald-600/80 hover:bg-emerald-500 active:scale-95
                   disabled:bg-slate-600 disabled:cursor-not-allowed rounded-xl font-medium transition-all"
      >
        Import Link
      </button>
      <button
        onClick={onImportSession}
        disabled={isDownloading}
        className="px-4 py-2.5 bg-amber-600/80 hover:bg-amber-500 active:scale-95
                   disabled:bg-slate-600 disabled:cursor-not-allowed rounded-xl font-medium transition-all"
      >
        Nhập phiên tải
      </button>
      <button
        onClick={onClearPending}
        disabled={pendingCount === 0}
        className="px-4 py-2.5 bg-yellow-600/80 hover:bg-yellow-500 active:scale-95
                   disabled:bg-slate-700 disabled:text-slate-500 disabled:cursor-not-allowed rounded-xl font-medium"
      >
        Xóa chờ ({pendingCount})
      </button>
      <button
        onClick={onClearCompleted}
        disabled={completedCount === 0}
        className="px-4 py-2.5 bg-slate-600/80 hover:bg-slate-500 active:scale-95
                   disabled:bg-slate-700 disabled:text-slate-500 disabled:cursor-not-allowed rounded-xl font-medium"
      >
        Xóa xong ({completedCount})
      </button>
      <button
        onClick={onClearAll}
        disabled={downloadsLength === 0}
        className="px-4 py-2.5 bg-red-600/80 hover:bg-red-500 active:scale-95
                   disabled:bg-slate-700 disabled:text-slate-500 disabled:cursor-not-allowed rounded-xl font-medium"
      >
        Xóa tất cả
      </button>
    </div>
  )
}

function ChannelSection({
  channels,
  channelsExpanded,
  isDownloading,
  isScanningChannel,
  isChannelCycling,
  cycleCurrentChannelIndex,
  cycleChannelListLength,
  cycleStatus,
  cycleCompletedVideos,
  cycleTotalVideos,
  hasScannedVideos,
  scannedVideos,
  onChannelsChange,
  onRemoveChannel,
  onClearAllChannels,
  onStopCycle,
  onToggleExpand,
  onScanChannel,
  onStartScannedDownload,
  onSessionClick,
  pausedSession,
  currentSession
}: {
  channels: string[]
  channelsExpanded: boolean
  isDownloading: boolean
  isScanningChannel: boolean
  isChannelCycling: boolean
  cycleCurrentChannelIndex: number
  cycleChannelListLength: number
  cycleStatus: string
  cycleCompletedVideos: number
  cycleTotalVideos: number
  hasScannedVideos: boolean
  scannedVideos: any[]
  onChannelsChange: (v: string[]) => void
  onRemoveChannel: (idx: number) => void
  onClearAllChannels: () => void
  onStopCycle: () => void
  onToggleExpand: () => void
  onScanChannel: () => void
  onStartScannedDownload: () => void
  onSessionClick: () => void
  pausedSession: { hasSession: boolean; pendingCount: number; totalCount: number }
  currentSession: {
    sessionID: string
    sessionDir: string
    totalChannels: number
    currentIndex: number
    isRunning: boolean
    isCompleted: boolean
    channels: any[]
  } | null
}) {
  const pendingVideos = scannedVideos.filter(v => v.status === 'pending').length
  const filledCount = channels.filter(c => c.trim()).length

  return (
    <div className="bg-slate-800/80 backdrop-blur rounded-2xl p-5 shadow-xl border border-slate-700">
      <div className="flex items-center justify-between mb-3">
        <label className="text-sm text-slate-300 flex items-center gap-2">
          <svg className="w-4 h-4 text-purple-400" fill="none" stroke="currentColor" viewBox="0 0 24 24">
            <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M7 4v16M17 4v16M3 8h4m10 0h4M3 12h18M3 16h4m10 0h4M4 20h16a1 1 0 001-1V5a1 1 0 00-1-1H4a1 1 0 00-1 1v14a1 1 0 001 1z" />
          </svg>
          Tải theo chu trình
        </label>
        <div className="flex items-center gap-3">
          {/* Nút Phiên - Kích hoạt phiên gần nhất */}
          {pausedSession.hasSession && (
            <button
              onClick={onSessionClick}
              disabled={isDownloading}
              className="px-4 py-1.5 bg-cyan-600 hover:bg-cyan-500 active:scale-95
                         disabled:bg-slate-600 disabled:cursor-not-allowed rounded-lg text-sm font-medium transition-all flex items-center gap-2"
            >
              <svg className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M12 8v4l3 3m6-3a9 9 0 11-18 0 9 9 0 0118 0z" />
              </svg>
              Phiên ({pausedSession.pendingCount}/{pausedSession.totalCount})
            </button>
          )}
          {isChannelCycling && (
            <span className="text-xs px-3 py-1 rounded-full bg-purple-500/20 text-purple-300 border border-purple-500/30">
              Kênh {cycleCurrentChannelIndex + 1}/{cycleChannelListLength}
            </span>
          )}
        </div>
      </div>

      {/* Session Info */}
      {currentSession && (
        <div className="mb-3 p-3 bg-cyan-500/10 rounded-xl border border-cyan-500/30">
          <div className="flex items-center justify-between">
            <div>
              <p className="text-sm text-cyan-300 font-medium flex items-center gap-2">
                <svg className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                  <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M12 8v4l3 3m6-3a9 9 0 11-18 0 9 9 0 0118 0z" />
                </svg>
                Phiên: {currentSession.sessionID}
              </p>
              <p className="text-xs text-slate-400 mt-1">
                {currentSession.totalChannels} kênh | Đang ở kênh {currentSession.currentIndex + 1}
              </p>
            </div>
            <div className="flex items-center gap-2">
              {/* Nút Tiếp tục - luôn hiện khi có session */}
              <button
                onClick={onSessionClick}
                disabled={isDownloading || isScanningChannel}
                className="px-3 py-1.5 bg-cyan-600 hover:bg-cyan-500 active:scale-95
                           disabled:bg-slate-600 disabled:cursor-not-allowed rounded-lg text-xs font-medium transition-all"
              >
                <svg className="w-4 h-4 inline mr-1" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                  <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M14.752 11.168l-3.197-2.132A1 1 0 0010 9.87v4.263a1 1 0 001.555.832l3.197-2.132a1 1 0 000-1.664z" />
                </svg>
                Tiếp tục
              </button>
              {currentSession.isCompleted ? (
                <span className="px-2 py-1 text-xs rounded-full bg-green-500/20 text-green-300">Hoàn thành</span>
              ) : currentSession.isRunning ? (
                <span className="px-2 py-1 text-xs rounded-full bg-blue-500/20 text-blue-300">Đang chạy</span>
              ) : (
                <span className="px-2 py-1 text-xs rounded-full bg-slate-600/50 text-slate-400">Tạm dừng</span>
              )}
            </div>
          </div>
        </div>
      )}

      {/* Cycle status */}
      {(isChannelCycling || isScanningChannel) && (
        <div className="mb-3 p-3 bg-purple-500/10 rounded-xl border border-purple-500/30">
          <div className="flex items-center justify-between">
            <p className="text-sm text-purple-300 flex items-center gap-2">
              <svg className="w-4 h-4 animate-spin" fill="none" viewBox="0 0 24 24">
                <circle className="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="4" />
                <path className="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
              </svg>
              {cycleStatus || 'Đang xử lý...'}
            </p>
            <button
              onClick={onStopCycle}
              className="px-3 py-1 bg-red-600 hover:bg-red-500 rounded-lg text-xs font-medium transition-all"
            >
              Dừng tải
            </button>
          </div>
          {isChannelCycling && (
            <p className="text-xs text-slate-400 mt-1">
              {cycleCompletedVideos}/{cycleTotalVideos} video đã tải
            </p>
          )}
        </div>
      )}

      {/* Scan result status */}
      {hasScannedVideos && !isScanningChannel && (
        <div className="mb-3 p-3 bg-green-500/10 rounded-xl border border-green-500/30">
          <p className="text-sm text-green-300 flex items-center gap-2">
            <svg className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
              <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M5 13l4 4L19 7" />
            </svg>
            {cycleStatus || `Đã quét xong: ${scannedVideos.length} video`}
          </p>
          <p className="text-xs text-slate-400 mt-1">Nhấn nút "Tải" để bắt đầu tải</p>
        </div>
      )}

      {/* Collapsible channel table */}
      <div className="mb-3">
        <div
          className="flex items-center justify-between cursor-pointer hover:bg-slate-700/30 rounded-lg px-3 py-2 transition-all"
          onClick={onToggleExpand}
        >
          <div className="flex items-center gap-2">
            <svg className={`w-4 h-4 text-purple-400 transition-transform ${channelsExpanded ? 'rotate-90' : ''}`} fill="none" stroke="currentColor" viewBox="0 0 24 24">
              <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M9 5l7 7-7 7" />
            </svg>
            <span className="text-sm text-slate-300">Danh sách kênh (100)</span>
            <span className="text-xs text-slate-500">- {filledCount} đã nhập</span>
          </div>
          <span className="text-xs text-slate-500">{channelsExpanded ? 'Thu gọn' : 'Mở rộng'}</span>
        </div>

        {channelsExpanded && (
          <div className="mt-2 max-h-[300px] overflow-y-auto border border-slate-600 rounded-lg">
            <table className="w-full text-sm">
              <thead className="bg-slate-700/50 sticky top-0">
                <tr>
                  <th className="px-2 py-1.5 text-left text-slate-400 font-medium w-12">#</th>
                  <th className="px-2 py-1.5 text-left text-slate-400 font-medium">Link kênh</th>
                </tr>
              </thead>
              <tbody>
                {channels.map((url, idx) => (
                  <tr key={idx} className={idx % 2 === 0 ? 'bg-slate-800/30' : ''}>
                    <td className="px-2 py-1.5 text-slate-500 text-xs">{idx + 1}</td>
                    <td className="px-2 py-1.5">
                      <input
                        type="text"
                        value={url}
                        onChange={(e) => {
                          const newChannels = [...channels]
                          newChannels[idx] = e.target.value
                          onChannelsChange(newChannels)
                        }}
                        disabled={isDownloading || isScanningChannel}
                        placeholder={`Link kênh ${idx + 1}...`}
                        className="w-full bg-transparent border-none outline-none text-slate-200 placeholder-slate-600 text-sm disabled:opacity-50"
                      />
                    </td>
                    <td className="px-2 py-1.5 w-10">
                      <button
                        onClick={() => onRemoveChannel(idx)}
                        disabled={isDownloading || isScanningChannel}
                        className="p-1 hover:bg-red-500/30 rounded disabled:opacity-30 disabled:cursor-not-allowed transition-all"
                        title="Xóa kênh"
                      >
                        <svg className="w-4 h-4 text-red-400" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                          <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M6 18L18 6M6 6l12 12" />
                        </svg>
                      </button>
                    </td>
                  </tr>
                ))}
                {channels.length >= 2 && (
                  <tr>
                    <td colSpan={3} className="px-2 py-1.5">
                      <button
                        onClick={onClearAllChannels}
                        disabled={isDownloading || isScanningChannel}
                        className="text-xs text-red-400 hover:text-red-300 hover:underline disabled:opacity-30 disabled:cursor-not-allowed"
                      >
                        Xóa tất cả {channels.length} kênh
                      </button>
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        )}

        <p className="text-xs text-slate-500 mt-2">
          Nhấn <kbd className="px-1.5 py-0.5 bg-slate-700 rounded text-purple-400">Ctrl</kbd> + <kbd className="px-1.5 py-0.5 bg-slate-700 rounded text-purple-400">Enter</kbd> hoặc nút "Quét" để quét kênh.
        </p>
      </div>

      {/* Scan and Download buttons */}
      <div className="flex gap-3 flex-wrap">
        <button
          onClick={onScanChannel}
          disabled={isDownloading || isScanningChannel}
          className="px-6 py-2 bg-purple-600 hover:bg-purple-500 active:scale-95
                     disabled:bg-slate-600 disabled:cursor-not-allowed rounded-xl font-medium transition-all flex items-center gap-2"
        >
          {isScanningChannel ? (
            <>
              <svg className="w-4 h-4 animate-spin" fill="none" viewBox="0 0 24 24">
                <circle className="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="4" />
                <path className="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
              </svg>
              Đang quét...
            </>
          ) : (
            <>
              <svg className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
              </svg>
              Quét
            </>
          )}
        </button>

        {hasScannedVideos && !isDownloading && (
          <button
            onClick={onStartScannedDownload}
            className="px-6 py-2 bg-green-600 hover:bg-green-500 active:scale-95 rounded-xl font-medium transition-all flex items-center gap-2"
          >
            <svg className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
              <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-4l-4 4m0 0l-4-4m4 4V4" />
            </svg>
            Tải ({pendingVideos})
          </button>
        )}

        {isScanningChannel && (
          <span className="flex items-center gap-2 text-sm text-purple-300">
            <svg className="w-4 h-4 animate-spin" fill="none" viewBox="0 0 24 24">
              <circle className="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="4" />
              <path className="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
            </svg>
            Đang quét video trong kênh...
          </span>
        )}
      </div>
    </div>
  )
}

function QuickAddSection({
  isDownloading,
  onAddUrls
}: {
  isDownloading: boolean
  onAddUrls: (text: string) => void | Promise<void>
}) {
  return (
    <div className="bg-slate-800/80 backdrop-blur rounded-2xl p-5 shadow-xl border border-slate-700">
      <label className="text-sm text-slate-300 mb-2 block flex items-center gap-2">
        <svg className="w-4 h-4 text-cyan-400" fill="none" stroke="currentColor" viewBox="0 0 24 24">
          <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M12 4v16m8-8H4" />
        </svg>
        Thêm link nhanh (mỗi dòng một link)
      </label>
      <textarea
        id="quick-add"
        placeholder="https://www.youtube.com/watch?v=...&#10;https://www.tiktok.com/@user/video/...&#10;https://www.facebook.com/..."
        disabled={isDownloading}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
            e.preventDefault()
            const textarea = e.target as HTMLTextAreaElement
            if (textarea?.value.trim()) {
              onAddUrls(textarea.value)
              textarea.value = ''
            }
          }
        }}
        className="w-full h-28 bg-slate-700/50 border border-slate-600 rounded-xl px-4 py-3 text-sm
                   focus:outline-none focus:ring-2 focus:ring-cyan-500 focus:border-transparent
                   placeholder-slate-500 resize-none disabled:opacity-50 transition-all"
      />
      <div className="flex justify-between items-center mt-3">
        <span className="text-xs text-slate-500">Hỗ trợ: YouTube, TikTok, Facebook, Instagram, X, Vimeo</span>
        <button
          onClick={() => {
            const textarea = document.getElementById('quick-add') as HTMLTextAreaElement
            if (textarea?.value) {
              onAddUrls(textarea.value)
              textarea.value = ''
            }
          }}
          disabled={isDownloading}
          className="px-5 py-2 bg-blue-600 hover:bg-blue-500 active:scale-95
                     disabled:bg-slate-600 disabled:cursor-not-allowed rounded-lg font-medium transition-all"
        >
          + Thêm vào danh sách
        </button>
      </div>
    </div>
  )
}

function ChannelFilterDropdown({
  channelFilter,
  uniqueChannelIndices,
  scannedVideos,
  onChannelFilterChange
}: {
  channelFilter: number | null
  uniqueChannelIndices: number[]
  scannedVideos: any[]
  onChannelFilterChange: (v: number | null) => void
}) {
  return (
    <div className="relative">
      <button
        onClick={() => {
          const menu = document.getElementById('channel-filter-menu')
          if (menu) menu.classList.toggle('hidden')
        }}
        className="flex items-center gap-1.5 px-3 py-1.5 bg-slate-700/50 hover:bg-slate-600/50 rounded-lg text-sm text-slate-300 transition-all"
      >
        <svg className="w-4 h-4 text-cyan-400" fill="none" stroke="currentColor" viewBox="0 0 24 24">
          <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M14.828 14.828a4 4 0 01-5.656 0M9 10h.01M15 10h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z" />
        </svg>
        <span className="font-medium">Kênh</span>
        <svg className="w-3 h-3" fill="none" stroke="currentColor" viewBox="0 0 24 24">
          <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M19 9l-7 7-7-7" />
        </svg>
      </button>

      <div
        id="channel-filter-menu"
        className="hidden absolute top-full left-0 mt-1 w-48 bg-slate-800 border border-slate-600 rounded-lg shadow-xl z-50 max-h-[300px] overflow-y-auto"
      >
        <button
          onClick={() => {
            onChannelFilterChange(null)
            document.getElementById('channel-filter-menu')?.classList.add('hidden')
          }}
          className={`w-full px-4 py-2 text-left text-sm hover:bg-slate-700/50 transition-all ${
            channelFilter === null ? 'text-cyan-400 bg-cyan-500/10' : 'text-slate-300'
          }`}
        >
          Tất cả ({scannedVideos.length})
        </button>
        {uniqueChannelIndices.map(chIdx => {
          const count = scannedVideos.filter(v => v.channelIndex === chIdx).length
          return (
            <button
              key={chIdx}
              onClick={() => {
                onChannelFilterChange(chIdx)
                document.getElementById('channel-filter-menu')?.classList.add('hidden')
              }}
              className={`w-full px-4 py-2 text-left text-sm hover:bg-slate-700/50 transition-all ${
                channelFilter === chIdx ? 'text-cyan-400 bg-cyan-500/10' : 'text-slate-300'
              }`}
            >
              Kênh {chIdx} ({count})
            </button>
          )
        })}
      </div>
    </div>
  )
}

// Status Filter Dropdown Component
function StatusFilterDropdown({
  statusFilter,
  statusCounts,
  onStatusFilterChange
}: {
  statusFilter: 'all' | 'pending' | 'completed' | 'error'
  statusCounts: { all: number; pending: number; completed: number; error: number }
  onStatusFilterChange: (v: 'all' | 'pending' | 'completed' | 'error') => void
}) {
  const filterOptions = [
    { key: 'all', label: 'Tất cả', count: statusCounts.all, color: 'text-slate-300', bgColor: 'bg-slate-600' },
    { key: 'pending', label: 'Chờ', count: statusCounts.pending, color: 'text-slate-400', bgColor: 'bg-slate-500' },
    { key: 'completed', label: 'Thành công', count: statusCounts.completed, color: 'text-green-400', bgColor: 'bg-green-500' },
    { key: 'error', label: 'Lỗi', count: statusCounts.error, color: 'text-red-400', bgColor: 'bg-red-500' }
  ]

  return (
    <div className="relative">
      <button
        onClick={() => {
          const menu = document.getElementById('status-filter-menu')
          if (menu) menu.classList.toggle('hidden')
        }}
        className="flex items-center gap-1.5 px-3 py-1.5 bg-slate-700/50 hover:bg-slate-600/50 rounded-lg text-sm text-slate-300 transition-all"
      >
        <svg className="w-4 h-4 text-green-400" fill="none" stroke="currentColor" viewBox="0 0 24 24">
          <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M9 12l2 2 4-4m6 2a9 9 0 11-18 0 9 9 0 0118 0z" />
        </svg>
        <span className="font-medium">Trạng thái</span>
        <svg className="w-3 h-3" fill="none" stroke="currentColor" viewBox="0 0 24 24">
          <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M19 9l-7 7-7-7" />
        </svg>
      </button>

      <div
        id="status-filter-menu"
        className="hidden absolute top-full right-0 mt-1 w-40 bg-slate-800 border border-slate-600 rounded-lg shadow-xl z-50"
      >
        {filterOptions.map(opt => (
          <button
            key={opt.key}
            onClick={() => {
              onStatusFilterChange(opt.key as any)
              document.getElementById('status-filter-menu')?.classList.add('hidden')
            }}
            className={`w-full px-4 py-2 text-left text-sm hover:bg-slate-700/50 transition-all flex items-center justify-between ${
              statusFilter === opt.key ? `${opt.color} bg-slate-700/30` : 'text-slate-300'
            }`}
          >
            <span>{opt.label}</span>
            <span className={`w-5 h-5 rounded-full ${opt.bgColor} text-white text-xs flex items-center justify-center`}>
              {opt.count}
            </span>
          </button>
        ))}
      </div>
    </div>
  )
}

function ViewFilterDropdown({
  viewFilter,
  viewCounts,
  onViewFilterChange
}: {
  viewFilter: number | null
  viewCounts: { all: number; hasView: number }
  onViewFilterChange: (v: number | null) => void
}) {
  const [inputValue, setInputValue] = useState('')
  const [isOpen, setIsOpen] = useState(false)

  const handleApply = () => {
    const num = parseInt(inputValue.replace(/[.,]/g, ''), 10)
    if (!isNaN(num) && num > 0) {
      onViewFilterChange(num)
      setIsOpen(false)
    }
  }

  const handleClear = () => {
    onViewFilterChange(null)
    setInputValue('')
    setIsOpen(false)
  }

  const formatLabel = (val: number) => {
    return val.toLocaleString('vi-VN')
  }

  const getMinViewLabel = (val: number) => {
    return `${formatLabel(val)}+`
  }

  return (
    <div className="relative">
      <button
        onClick={() => setIsOpen(!isOpen)}
        className="flex items-center gap-1.5 px-3 py-1.5 bg-slate-700/50 hover:bg-slate-600/50 rounded-lg text-sm text-slate-300 transition-all"
        title="Lọc theo lượt xem"
      >
        <svg className="w-4 h-4 text-yellow-400" fill="none" stroke="currentColor" viewBox="0 0 24 24">
          <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M15 12a3 3 0 11-6 0 3 3 0 016 0z" />
          <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M2.458 12C3.732 7.943 7.523 5 12 5c4.478 0 8.268 2.943 9.542 7-1.274 4.057-5.064 7-9.542 7-4.477 0-8.268-2.943-9.542-7z" />
        </svg>
        <span className="font-medium">Lượt xem</span>
        <svg className="w-3 h-3" fill="none" stroke="currentColor" viewBox="0 0 24 24">
          <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M19 9l-7 7-7-7" />
        </svg>
      </button>

      {isOpen && (
        <div className="absolute top-full left-0 mt-1 w-72 bg-slate-800 border border-slate-600 rounded-xl shadow-xl z-50 p-4">
          <div className="text-sm text-slate-400 mb-3 leading-relaxed">
            Nhập số lượt xem tối thiểu.
            <br />
            <span className="text-slate-500 text-xs">
              Ví dụ: 50000 sẽ giữ lại video có lượt xem từ 50000 trở lên.
            </span>
          </div>

          <div className="flex gap-2 mb-3">
            <input
              type="text"
              value={inputValue}
              onChange={e => {
                const raw = e.target.value.replace(/[^0-9]/g, '')
                setInputValue(raw ? parseInt(raw, 10).toLocaleString('vi-VN') : '')
              }}
              onKeyDown={e => {
                if (e.key === 'Enter') handleApply()
              }}
              placeholder="VD: 50000"
              className="flex-1 px-3 py-2 bg-slate-700 border border-slate-600 rounded-lg text-sm text-white placeholder-slate-500 focus:outline-none focus:border-cyan-500"
            />
          </div>

          {viewFilter !== null && (
            <div className="text-xs text-cyan-400 mb-3 px-2 py-1.5 bg-cyan-500/10 rounded-lg">
              Đang lọc: ≥ {getMinViewLabel(viewFilter)} view ({viewCounts.hasView} video có dữ liệu)
            </div>
          )}

          <div className="flex gap-2">
            <button
              onClick={handleApply}
              disabled={!inputValue.replace(/,/g, '')}
              className="flex-1 px-3 py-2 bg-cyan-600 hover:bg-cyan-500 disabled:bg-slate-700 disabled:text-slate-500 text-white text-sm font-medium rounded-lg transition-all"
            >
              Áp dụng
            </button>
            {viewFilter !== null && (
              <button
                onClick={handleClear}
                className="px-3 py-2 bg-slate-700 hover:bg-slate-600 text-slate-300 text-sm rounded-lg transition-all"
              >
                Bỏ lọc
              </button>
            )}
            <button
              onClick={() => setIsOpen(false)}
              className="px-3 py-2 bg-slate-700 hover:bg-slate-600 text-slate-300 text-sm rounded-lg transition-all"
            >
              Đóng
            </button>
          </div>
        </div>
      )}
    </div>
  )
}

function VideoItem({
  item,
  index,
  isDownloading,
  downloadsLength,
  onRemove,
  onMoveUp,
  onMoveDown,
  isSelected,
  onToggleSelect
}: {
  item: any
  index: number
  isDownloading: boolean
  downloadsLength: number
  onRemove: () => void
  onMoveUp: () => void
  onMoveDown: () => void
  isSelected?: boolean
  onToggleSelect?: () => void
}) {
  const getPlatformColor = (platform: string) => {
    switch (platform) {
      case 'YouTube': return 'bg-red-500'
      case 'TikTok': return 'bg-pink-500'
      case 'Facebook': return 'bg-blue-600'
      case 'Instagram': return 'bg-gradient-to-r from-purple-500 to-pink-500'
      case 'X/Twitter': return 'bg-gray-800'
      case 'Vimeo': return 'bg-cyan-500'
      default: return 'bg-slate-500'
    }
  }

  const getStatusText = (status: string, progress: number) => {
    switch (status) {
      case 'pending': return 'Chờ xử lý'
      case 'downloading': return `${progress}%`
      case 'completed': return 'Hoàn thành'
      case 'error': return 'Lỗi'
      case 'stopped': return 'Đã dừng'
      default: return ''
    }
  }

  const getStatusColor = (status: string) => {
    switch (status) {
      case 'pending': return 'text-slate-500'
      case 'downloading': return 'text-blue-400 font-medium'
      case 'completed': return 'text-green-400'
      case 'error': return 'text-red-400'
      case 'stopped': return 'text-yellow-400'
      default: return 'text-slate-500'
    }
  }

  const getBgColor = (status: string) => {
    switch (status) {
      case 'downloading': return 'bg-blue-500/5 animate-pulse'
      case 'completed': return 'bg-green-500/5'
      case 'error': return 'bg-red-500/5'
      default: return ''
    }
  }

  const [titleExpanded, setTitleExpanded] = useState(false)

  const showRetryCheckbox = ['completed', 'error', 'stopped'].includes(item.status)
  const titleLines = 2

  return (
    <div
      className={`px-6 py-3 flex items-center gap-4 hover:bg-slate-700/30 transition-all duration-200 ${getBgColor(item.status)}`}
    >
      {showRetryCheckbox && (
        <input
          type="checkbox"
          checked={isSelected || false}
          onChange={onToggleSelect}
          className="w-5 h-5 rounded border-slate-500 text-cyan-500 focus:ring-cyan-500 focus:ring-offset-0 bg-slate-700 cursor-pointer flex-shrink-0"
        />
      )}

      {!showRetryCheckbox && (
        <div className="w-5 h-5 flex-shrink-0" />
      )}

      <div className="w-8 h-8 rounded-full bg-gradient-to-br from-cyan-500 to-blue-600 flex items-center justify-center text-sm font-bold text-white flex-shrink-0 shadow-lg">
        {index + 1}
      </div>

      {item.channelIndex && (
        <div className="px-2 py-0.5 rounded text-xs font-medium bg-purple-500/20 text-purple-300 flex-shrink-0">
          K{item.channelIndex}
        </div>
      )}

      <div className={`w-3 h-3 rounded-full ${getPlatformColor(item.platform)} flex-shrink-0 shadow-md`} />

      <div className="flex-1 min-w-0 flex items-start gap-2">
        <div className="flex-1 min-w-0">
          {item.title ? (
            <div>
              <div className="flex items-start gap-1.5">
                <p
                  className={`text-sm font-medium text-slate-200 ${
                    titleExpanded ? '' : 'line-clamp-2'
                  }`}
                  title={item.title}
                >
                  {item.title}
                </p>
                <button
                  onClick={() => setTitleExpanded(v => !v)}
                  className="flex-shrink-0 mt-0.5 p-0.5 rounded text-slate-400 hover:text-cyan-400 hover:bg-slate-700/50 transition-all"
                  title={titleExpanded ? 'Thu gọn tiêu đề' : 'Xem đầy đủ tiêu đề'}
                >
                  <svg className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24"
                    style={{ transform: titleExpanded ? 'rotate(180deg)' : 'none', transition: 'transform 0.2s' }}>
                    <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M8 9l4-4 4 4m0 6l-4 4-4-4" />
                  </svg>
                </button>
              </div>
            </div>
          ) : (
            <p className="text-sm text-slate-400">Không có tiêu đề</p>
          )}
          <p className="text-xs truncate text-slate-500" title={item.url}>
            {item.url}
          </p>
          <div className="flex items-center gap-2 mt-0.5 flex-wrap">
            <span className="text-xs px-2 py-0.5 rounded-full bg-slate-700 text-slate-400">{item.platform}</span>
            <span className={`text-xs ${getStatusColor(item.status)}`}>{getStatusText(item.status, item.progress)}</span>
            {item.viewCount !== undefined && item.viewCount > 0 && (
              <span className={`text-xs px-2 py-0.5 rounded-full font-medium ${
                item.viewCount >= 100000
                  ? 'bg-amber-500/20 text-amber-400'
                  : 'bg-blue-500/20 text-blue-400'
              }`} title={`${item.viewCount.toLocaleString()} lượt xem`}>
                {item.viewCount >= 1000000
                  ? `${(item.viewCount / 1000000).toFixed(1)}M views`
                  : item.viewCount >= 1000
                    ? `${(item.viewCount / 1000).toFixed(1)}K views`
                    : `${item.viewCount} views`}
              </span>
            )}
          </div>
        </div>
      </div>

      <div className="w-36 flex-shrink-0">
        <div className="h-2 bg-slate-700 rounded-full overflow-hidden shadow-inner">
          <div
            className={`h-full transition-all duration-300 ease-out rounded-full ${
              item.status === 'completed' ? 'bg-gradient-to-r from-green-400 to-emerald-500' :
              item.status === 'error' ? 'bg-red-500' :
              item.status === 'downloading' ? 'bg-gradient-to-r from-cyan-500 via-blue-500 to-purple-500 animate-pulse' :
              item.status === 'stopped' ? 'bg-yellow-500' :
              'bg-slate-600'
            }`}
            style={{ width: `${item.progress}%` }}
          />
        </div>
      </div>

      <div className="flex items-center gap-1 flex-shrink-0">
        <button onClick={onMoveUp} disabled={index === 0 || isDownloading}
          className="p-1.5 hover:bg-slate-600 rounded-lg disabled:opacity-30 disabled:cursor-not-allowed transition-all active:scale-90"
          title="Lên">
          <svg className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
            <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M5 15l7-7 7 7" />
          </svg>
        </button>
        <button onClick={onMoveDown} disabled={index === downloadsLength - 1 || isDownloading}
          className="p-1.5 hover:bg-slate-600 rounded-lg disabled:opacity-30 disabled:cursor-not-allowed transition-all active:scale-90"
          title="Xuống">
          <svg className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
            <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M19 9l-7 7-7-7" />
          </svg>
        </button>
        <button onClick={onRemove} disabled={isDownloading}
          className="p-1.5 hover:bg-red-500/30 rounded-lg disabled:opacity-30 disabled:cursor-not-allowed transition-all active:scale-90"
          title="Xóa">
          <svg className="w-4 h-4 text-red-400" fill="none" stroke="currentColor" viewBox="0 0 24 24">
            <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M6 18L18 6M6 6l12 12" />
          </svg>
        </button>
      </div>
    </div>
  )
}

function VideoListSection({
  videoList,
  filteredList,
  hasScannedVideos,
  channelFilter,
  uniqueChannelIndices,
  statusFilter,
  statusCounts,
  viewFilter,
  viewCounts,
  isDownloading,
  downloadsLength,
  pendingCount,
  downloadingCount,
  completedCount,
  errorCount,
  selectedForRetry,
  selectAllCompleted,
  selectAllCompletedRef,
  onChannelFilterChange,
  onStatusFilterChange,
  onViewFilterChange,
  onRemoveItem,
  onMoveUp,
  onMoveDown,
  onToggleSelectItem,
  onSelectAllCompleted,
  onRetrySelected,
  onClearSelection,
  onDownloadFilteredAll,
  onDeleteFilteredAll,
  onRetryFilteredAll
}: {
  videoList: any[]
  filteredList: any[]
  hasScannedVideos: boolean
  channelFilter: number | null
  uniqueChannelIndices: number[]
  statusFilter: 'all' | 'pending' | 'completed' | 'error'
  statusCounts: { all: number; pending: number; completed: number; error: number }
  viewFilter: number | null
  viewCounts: { all: number; hasView: number }
  isDownloading: boolean
  downloadsLength: number
  pendingCount: number
  downloadingCount: number
  completedCount: number
  errorCount: number
  selectedForRetry: Set<number>
  selectAllCompleted: boolean
  selectAllCompletedRef: React.MutableRefObject<boolean>
  onChannelFilterChange: (v: number | null) => void
  onStatusFilterChange: (v: 'all' | 'pending' | 'completed' | 'error') => void
  onViewFilterChange: (v: number | null) => void
  onRemoveItem: (id: number) => void
  onMoveUp: (index: number) => void
  onMoveDown: (index: number) => void
  onToggleSelectItem: (id: number) => void
  onSelectAllCompleted: (checked: boolean) => void
  onRetrySelected: () => void
  onClearSelection: () => void
  onDownloadFilteredAll: () => void
  onDeleteFilteredAll: () => void
  onRetryFilteredAll: () => void
}) {
  const retryableCount = filteredList.filter(v => ['completed', 'error', 'stopped'].includes(v.status)).length

  return (
    <div className="bg-slate-800/80 backdrop-blur rounded-2xl shadow-xl border border-slate-700 overflow-hidden">
      <div className="px-6 py-4 border-b border-slate-700 flex items-center justify-between bg-slate-800/50">
        <div className="flex items-center gap-3">
          <h2 className="text-lg font-semibold flex items-center gap-2">
            <svg className="w-5 h-5 text-cyan-400" fill="none" stroke="currentColor" viewBox="0 0 24 24">
              <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M4 6h16M4 10h16M4 14h16M4 18h16" />
            </svg>
            Danh sách Video ({videoList.length})
            {hasScannedVideos && (
              <span className="text-xs px-2 py-0.5 bg-purple-500/20 text-purple-300 rounded-full">Đã quét</span>
            )}
          </h2>

          {hasScannedVideos && (
            <ChannelFilterDropdown
              channelFilter={channelFilter}
              uniqueChannelIndices={uniqueChannelIndices}
              scannedVideos={videoList}
              onChannelFilterChange={onChannelFilterChange}
            />
          )}

          {/* Status Filter - hiển thị khi có video (cả scan và import) */}
          <StatusFilterDropdown
            statusFilter={statusFilter}
            statusCounts={statusCounts}
            onStatusFilterChange={onStatusFilterChange}
          />

          {/* View Filter - hiển thị khi có video đã quét với view count */}
          <ViewFilterDropdown
            viewFilter={viewFilter}
            viewCounts={viewCounts}
            onViewFilterChange={onViewFilterChange}
          />
        </div>

        <div className="flex items-center gap-4">
          {/* Bulk actions for filtered list - bên trái nút Chọn tất cả */}
          {filteredList.length > 0 && !isDownloading && (
            <div className="flex items-center gap-1.5">
              <button
                onClick={onDownloadFilteredAll}
                className="px-2.5 py-1 bg-indigo-600/80 hover:bg-indigo-500 text-white text-xs font-medium rounded-lg transition-all flex items-center gap-1"
                title="Tải video đã lọc"
              >
                <svg className="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                  <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-4l-4 4m0 0l-4-4m4 4V4" />
                </svg>
                Tải video đã lọc
              </button>
              <button
                onClick={onRetryFilteredAll}
                className="px-2.5 py-1 bg-orange-600/80 hover:bg-orange-500 text-white text-xs font-medium rounded-lg transition-all flex items-center gap-1"
                title="Tải lại tất cả video đã lọc"
              >
                <svg className="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                  <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15" />
                </svg>
                Tải lại
              </button>
              <button
                onClick={onDeleteFilteredAll}
                className="px-2.5 py-1 bg-rose-600/80 hover:bg-rose-500 text-white text-xs font-medium rounded-lg transition-all flex items-center gap-1"
                title="Xóa tất cả video đã lọc"
              >
                <svg className="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                  <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" />
                </svg>
                Xóa tất cả
              </button>
            </div>
          )}

          {/* Select All section - luôn hiển thị khi có video đang hiển thị */}
          {filteredList.length > 0 && (
            <div className="flex items-center gap-2">
              <input
                type="checkbox"
                checked={selectAllCompleted}
                onChange={() => onSelectAllCompleted(!selectAllCompletedRef.current)}
                className="w-4 h-4 rounded border-slate-500 text-cyan-500 focus:ring-cyan-500 focus:ring-offset-0 bg-slate-700 cursor-pointer"
                title="Chọn tất cả video completed/error đang hiển thị"
              />
              <span className="text-xs text-slate-400">
                Chọn tất cả ({filteredList.filter(v => ['completed', 'error'].includes(v.status)).length})
              </span>
            </div>
          )}

          {/* Retry selected button - hiện khi có video được chọn */}
          {selectedForRetry.size > 0 && (
            <>
              <button
                onClick={onRetrySelected}
                className="px-3 py-1 bg-orange-500 hover:bg-orange-400 text-white text-xs font-medium rounded-lg transition-all flex items-center gap-1"
              >
                <svg className="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                  <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15" />
                </svg>
                Tải lại ({selectedForRetry.size})
              </button>
              <button
                onClick={onClearSelection}
                className="px-3 py-1 bg-slate-600 hover:bg-slate-500 text-white text-xs font-medium rounded-lg transition-all"
              >
                Bỏ chọn
              </button>
            </>
          )}

          <div className="flex gap-4 text-sm">
            {pendingCount > 0 && (
              <span className="flex items-center gap-1 text-slate-400">
                <span className="w-2 h-2 rounded-full bg-slate-500"></span>
                Chờ: {pendingCount}
              </span>
            )}
            {downloadingCount > 0 && (
              <span className="flex items-center gap-1 text-blue-400">
                <svg className="w-4 h-4 animate-spin" fill="none" viewBox="0 0 24 24">
                  <circle className="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="4" />
                  <path className="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
                </svg>
                Đang tải: {downloadingCount}
              </span>
            )}
            {completedCount > 0 && (
              <span className="flex items-center gap-1 text-green-400">
                <svg className="w-4 h-4" fill="currentColor" viewBox="0 0 20 20">
                  <path fillRule="evenodd" d="M10 18a8 8 0 100-16 8 8 0 000 16zm3.707-9.293a1 1 0 00-1.414-1.414L9 10.586 7.707 9.293a1 1 0 00-1.414 1.414l2 2a1 1 0 001.414 0l4-4z" clipRule="evenodd" />
                </svg>
                {completedCount}
              </span>
            )}
            {errorCount > 0 && (
              <span className="flex items-center gap-1 text-red-400">
                <svg className="w-4 h-4" fill="currentColor" viewBox="0 0 20 20">
                  <path fillRule="evenodd" d="M10 18a8 8 0 100-16 8 8 0 000 16zM8.707 7.293a1 1 0 00-1.414 1.414L8.586 10l-1.293 1.293a1 1 0 101.414 1.414L10 11.414l1.293 1.293a1 1 0 001.414-1.414L11.414 10l1.293-1.293a1 1 0 00-1.414-1.414L10 8.586 8.707 7.293z" clipRule="evenodd" />
                </svg>
                Lỗi: {errorCount}
              </span>
            )}
          </div>
        </div>
      </div>

      <div className="max-h-[400px] overflow-y-auto">
        {filteredList.length === 0 ? (
          <div className="py-16 text-center text-slate-500">
            <svg className="w-16 h-16 mx-auto mb-4 opacity-50" fill="none" stroke="currentColor" viewBox="0 0 24 24">
              <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={1.5} d="M7 4v16M17 4v16M3 8h4m10 0h4M3 12h18M3 16h4m10 0h4M4 20h16a1 1 0 001-1V5a1 1 0 00-1-1H4a1 1 0 00-1 1v14a1 1 0 001 1z" />
            </svg>
            <p className="text-lg">Không có video nào</p>
            <p className="text-sm mt-1">{channelFilter !== null ? 'Kênh này không có video' : 'Quét kênh để hiện video'}</p>
          </div>
        ) : (
          <div className="divide-y divide-slate-700/50">
            {filteredList.map((item, index) => (
              <VideoItem
                key={item.id}
                item={item}
                index={index}
                isDownloading={isDownloading}
                downloadsLength={downloadsLength}
                onRemove={() => onRemoveItem(item.id)}
                onMoveUp={() => onMoveUp(index)}
                onMoveDown={() => onMoveDown(index)}
                isSelected={selectedForRetry.has(item.id)}
                onToggleSelect={() => onToggleSelectItem(item.id)}
              />
            ))}
          </div>
        )}
      </div>

      {/* Action bar at bottom */}
      <div className="px-6 py-4 border-t border-slate-700 bg-slate-800/50 flex items-center justify-between">
        <div className="text-sm text-slate-400">
          {videoList.length} video | {completedCount} hoàn thành | {errorCount} lỗi
        </div>
      </div>
    </div>
  )
}

function ActionButtons({
  pendingCount,
  filteredPendingCount,
  viewFilter,
  filteredList,
  hasScannedVideos,
  isDownloading,
  onClearPending,
  onStartDownload,
  onStopAll,
  onDownloadFiltered,
  onDownloadFilteredAll,
  onDeleteFilteredAll,
  onRetryFilteredAll
}: {
  pendingCount: number
  filteredPendingCount: number
  viewFilter: number | null
  filteredList: any[]
  hasScannedVideos: boolean
  isDownloading: boolean
  onClearPending: () => void
  onStartDownload: () => void
  onStopAll: () => void
  onDownloadFiltered: (threshold: number) => void
  onDownloadFilteredAll: () => void
  onDeleteFilteredAll: () => void
  onRetryFilteredAll: () => void
}) {
  const hasFiltered = filteredList.length > 0

  return (
    <div className="flex flex-col gap-2">
      {/* Main action row */}
      <div className="flex gap-3">
        {isDownloading ? (
          <>
            <button
              onClick={onStopAll}
              className="flex-1 py-4 rounded-2xl font-bold transition-all flex items-center justify-center gap-2
                         bg-red-600 hover:bg-red-500 active:scale-[0.98] shadow-lg cursor-pointer"
            >
              <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M21 12a9 9 0 11-18 0 9 9 0 0118 0z" />
                <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M9 10a1 1 0 011-1h4a1 1 0 011 1v4a1 1 0 01-1 1h-4a1 1 0 01-1-1v-4z" />
              </svg>
              Dừng tải
            </button>
            <button
              onClick={onClearPending}
              disabled={pendingCount === 0}
              className={`px-6 py-4 rounded-2xl font-medium transition-all ${
                pendingCount === 0
                  ? 'bg-slate-700 text-slate-500 cursor-not-allowed'
                  : 'bg-yellow-600/80 hover:bg-yellow-500 active:scale-[0.98] cursor-pointer'
              }`}
            >
              Xóa chờ
            </button>
          </>
        ) : (
          <>
            <button
              onClick={onStartDownload}
              disabled={pendingCount === 0}
              className={`flex-1 py-4 rounded-2xl font-bold transition-all flex items-center justify-center gap-2 ${
                pendingCount === 0
                  ? 'bg-slate-700 text-slate-500 cursor-not-allowed'
                  : 'bg-green-600 hover:bg-green-500 active:scale-[0.98] shadow-lg cursor-pointer'
              }`}
            >
              <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-4l-4 4m0 0l-4-4m4 4V4" />
              </svg>
              Tải ({pendingCount})
            </button>
            <button
              onClick={onClearPending}
              disabled={pendingCount === 0}
              className={`px-6 py-4 rounded-2xl font-medium transition-all ${
                pendingCount === 0
                  ? 'bg-slate-700 text-slate-500 cursor-not-allowed'
                  : 'bg-yellow-600/80 hover:bg-yellow-500 active:scale-[0.98] cursor-pointer'
              }`}
            >
              Xóa chờ
            </button>

            {/* View filter download button - only show when scanning and view filter is active */}
            {hasScannedVideos && viewFilter !== null && filteredPendingCount > 0 && (
              <button
                onClick={() => onDownloadFiltered(viewFilter)}
                className="px-4 py-4 rounded-2xl font-medium transition-all flex items-center gap-2 bg-cyan-600 hover:bg-cyan-500 active:scale-[0.98] cursor-pointer"
              >
                <svg className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                  <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M3 4a1 1 0 011-1h16a1 1 0 011 1v2.586a1 1 0 01-.293.707l-6.414 6.414a1 1 0 00-.293.707V17l-4 4v-6.586a1 1 0 00-.293-.707L3.293 7.293A1 1 0 013 6.586V4z" />
                </svg>
                Tải đã lọc ({filteredPendingCount})
              </button>
            )}
          </>
        )}
      </div>
    </div>
  )
}

export default App
