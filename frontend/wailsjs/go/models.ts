export namespace main {
	
	export class ShortsChannelInfo {
	    name: string;
	    srcDir: string;
	    outDir: string;
	    totalClips: number;
	    usedClips: number;
	    remainingClips: number;
	    doneOutputs: number;
	    estOutputs: number;
	    status: string;
	
	    static createFrom(source: any = {}) {
	        return new ShortsChannelInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.srcDir = source["srcDir"];
	        this.outDir = source["outDir"];
	        this.totalClips = source["totalClips"];
	        this.usedClips = source["usedClips"];
	        this.remainingClips = source["remainingClips"];
	        this.doneOutputs = source["doneOutputs"];
	        this.estOutputs = source["estOutputs"];
	        this.status = source["status"];
	    }
	}
	export class ShortsChannelTask {
	    id: string;
	    name: string;
	    srcDir: string;
	    outDir: string;
	
	    static createFrom(source: any = {}) {
	        return new ShortsChannelTask(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.srcDir = source["srcDir"];
	        this.outDir = source["outDir"];
	    }
	}
	export class ShortsMergeSettings {
	    speed: number;
	    minClips: number;
	    minDurationSec: number;
	    resolution: string;
	    mergeRemainder: boolean;
	    concurrency: number;
	
	    static createFrom(source: any = {}) {
	        return new ShortsMergeSettings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.speed = source["speed"];
	        this.minClips = source["minClips"];
	        this.minDurationSec = source["minDurationSec"];
	        this.resolution = source["resolution"];
	        this.mergeRemainder = source["mergeRemainder"];
	        this.concurrency = source["concurrency"];
	    }
	}
	export class ShortsSystemInfo {
	    ffmpegPath: string;
	    ffprobePath: string;
	    encoder: string;
	    encoderName: string;
	    ready: boolean;
	    error: string;
	
	    static createFrom(source: any = {}) {
	        return new ShortsSystemInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ffmpegPath = source["ffmpegPath"];
	        this.ffprobePath = source["ffprobePath"];
	        this.encoder = source["encoder"];
	        this.encoderName = source["encoderName"];
	        this.ready = source["ready"];
	        this.error = source["error"];
	    }
	}
	export class UpdateInfo {
	    hasUpdate: boolean;
	    current: string;
	    latest: string;
	    downloadURL: string;
	    checksumURL: string;
	    body: string;
	
	    static createFrom(source: any = {}) {
	        return new UpdateInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hasUpdate = source["hasUpdate"];
	        this.current = source["current"];
	        this.latest = source["latest"];
	        this.downloadURL = source["downloadURL"];
	        this.checksumURL = source["checksumURL"];
	        this.body = source["body"];
	    }
	}
	export class VideoMetadata {
	    url: string;
	    title: string;
	    viewCount: number;
	    duration: number;
	
	    static createFrom(source: any = {}) {
	        return new VideoMetadata(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.url = source["url"];
	        this.title = source["title"];
	        this.viewCount = source["viewCount"];
	        this.duration = source["duration"];
	    }
	}

}

