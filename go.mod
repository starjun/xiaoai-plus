module github.com/mac/xiaoai-plus

go 1.22

require (
	github.com/guohuiyuan/go-music-api v0.0.0
	github.com/guohuiyuan/music-lib v1.1.2
)

require golang.org/x/text v0.21.0 // indirect

replace github.com/guohuiyuan/go-music-api => ../gomusic/src

replace github.com/guohuiyuan/music-lib => ../gomusic/music-lib
