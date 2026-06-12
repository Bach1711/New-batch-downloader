export namespace main {
	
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

