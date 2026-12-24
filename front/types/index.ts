export type ResultVO<T> = {
    code: number
    message?: string
    data: T
}

export type LoginResp = {
    id: number
    token: string
    username: string
    role?: string
}

export type CommentVO = {
    id: number
    content: string
    username: string
    website?: string
    replyTo: string
    createdAt: string
    updatedAt: string
    memoId: number
    author: number
    // 被回复评论的主键，站内通知靠它精确定位"回复了谁"
    replyToId?: number
    // 被回复那条评论的作者 id（后端按 replyToId 反查填的），点名字跳对方朋友圈用
    replyToAuthor?: string
}

/** 站内通知（铃铛里的一条） */
export type NotificationVO = {
    id: number
    userId: number
    actorId: number
    actorName: string
    memoId: number
    commentId: number
    // memo_comment = 评论了我的朋友圈；comment_reply = 回复了我的评论
    type: string
    content: string
    memoText: string
    isRead: boolean
    createdAt: string
}


export type  MemoVO = {
    id: number
    content: string
    location: string
    imgs: string
    favCount: number
    userId: number
    createdAt: string
    updatedAt: string
    externalFavicon: string
    pinned: string
    ext: string
    externalTitle: string
    externalUrl: string
    showType: number
    user: UserVO,
    comments: Array<CommentVO>
    tags: string
    imgConfigs: Array<{
        url: string;
        thumbUrl: string;
    }>
    // 由后端按当前登录者实时计算
    likedByMe?: boolean
    likeUsers?: Array<string>
    // 和 likeUsers 同序的用户 id：点昵称跳「对方的朋友圈」用，光有名字会跳错同名用户
    likeUids?: Array<number>
    // 可见分组 id，逗号分隔；空 = 所有人可见（v47）
    visibleGroups?: string
}

export type UserVO = {
    id: number
    username: string
    nickname: string
    avatarUrl: string
    slogan: string
    coverUrl: string
    email: string
    role?: string
}
export type SysConfigVO = {
    version: string,
    commitId: string,
    adminUserName: string,
    title: string,
    favicon: string,
    beiAnNo: string,
    css: string,
    js: string,
    rss: string,
    enableAutoLoadNextPage: boolean
    enableS3: boolean
    enableRegister: boolean
    enableGoogleRecaptcha: boolean,
    googleSiteKey: string,
    enableComment: boolean,
    maxCommentLength: number,
    memoMaxHeight: number,
    commentOrder: 'desc' | 'asc',
    timeFormat: 'timeAgo' | 'time',
    s3:{
        thumbnailSuffix:string
    }
    enableEmail: boolean
    smtpHost: string
    smtpPort: string
    smtpUsername: string
    smtpPassword: string
}


export type MetingJSDTO = {
    id: string | undefined
    api: string | undefined
    server: "netease" | "tencent" | "kugou" | "xiami" | "baidu" | undefined,
    type: "song" | "playlist" | "album" | "search" | "artist" | undefined
}

export type MetingMusicServer = Exclude<MetingJSDTO['server'], undefined>
export type MetingMusicType = Exclude<MetingJSDTO['type'], undefined>


export type ExtDTO = {
    music: MusicDTO,
    doubanBook: DoubanBook,
    doubanMovie: DoubanMovie,
    video: Video,
}

export type MusicDTO = {
    id?: string,
    server?: MetingMusicServer,
    type?: MetingMusicType,
    api?: string
}

export type DoubanBook = {
    url?: string
    id?: string
    title?: string
    desc?: string
    image?: string
    isbn?: string
    author?: string
    rating?: string
    pubDate?: string
    keywords?: string
    // 来源：空 / 'douban' 是豆瓣，'weread' 是微信读书
    source?: 'douban' | 'weread'
    // 微信读书的 bookId，用来拼 App 深链 weread://reading?bId=
    wereadId?: string
}

export type DoubanMovie = {
    url?: string
    id?: string
    title?: string
    desc?: string
    image?: string
    director?: string
    releaseDate?: string
    rating?: string
    actors?: string
    runtime?: string
}

export type Video = {
    type: 'youtube' | 'bilibili' | 'online'
    value: string
    /**
     * 封面帧地址（v39）。
     * 本地视频上传时用 canvas 抓一帧传上去，列表里就不用只显示一个播放图标了。
     * 老视频没有这个字段，VideoPreview 会自己补一帧再回写。
     */
    poster?: string
}

export type VideoType = Video["type"]

export type Friend = {
    id: number;
    name: string;
    icon: string;
    url: string;
    desc: string;
}
