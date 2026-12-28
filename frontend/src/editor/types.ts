export type ChannelStatus = 'queued' | 'running' | 'done' | 'empty'

export type FilterMode = 'all' | 'queued' | 'done' | 'empty'

export interface MergeChannelItem {
  id: string
  name: string
  srcDir: string
  outDir: string
  totalClips: number
  usedClips: number
  remainingClips: number
  doneOutputs: number
  estOutputs: number
  selected: boolean
  status: ChannelStatus
  errorCount: number
  etaSec: number
  avgSecPerVideo: number
  currentFile?: string
}

export interface MergeSettings {
  speed: number
  minClips: number
  minDurationSec: number
  resolution: '1080x1920' | '1920x1080'
  mergeRemainder: boolean
  concurrency: number
}

export interface BatchSlot {
  id: number
  srcDir: string
  outDir: string
}

export interface DownloadFolderRow {
  id: number
  videoDir: string
  sessionDir: string
}

export interface DownloadedChannelNotice {
  id: string
  channelUrl: string
  folderPath: string
  channelName: string
  successCount: number
  sentToMerger?: boolean
}

export interface ExternalChannelImport {
  key: number
  pairs: Array<{ srcDir: string; outDir: string }>
}

export interface EditorLogEntry {
  id: number
  time: string
  level: 'info' | 'ok' | 'warn' | 'error'
  message: string
}

export interface EditorProgressEvent {
  channelId: string
  channelName: string
  status: ChannelStatus
  doneOutputs: number
  estOutputs: number
  usedClips: number
  totalClips: number
  currentFile: string
  encoder: string
  avgSecPerVideo: number
  etaSec: number
  errorCount: number
}

export interface EditorChannelDoneEvent {
  channelId: string
  channelName: string
  status: ChannelStatus
  doneOutputs?: number
  estOutputs?: number
  usedClips?: number
  totalClips?: number
  errorCount: number
  errorMessage?: string
}

export interface EditorQueueDoneEvent {
  stopped: boolean
  totalChannels: number
  completedChannels: number
  totalOutputs: number
  errorCount: number
}

export interface EditorLogEvent {
  level: 'info' | 'ok' | 'warn' | 'error'
  message: string
  time: string
}
