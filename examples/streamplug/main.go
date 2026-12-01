// streamplug：M3 E 段数据面 fixture（§3.5 ADR-5）——声明 dataChannel
// （maxFrameBytes=2MB），announce 到达后向管道写 1MB 模式字节并关闭。
// 宿主侧从 pipeName 直连读回比对（harness stream 用例）。
package main

import (
	"log"
	"os"

	sdk "superware/sdk/go"
)

func main() {
	log.SetOutput(os.Stderr) // §5.2 stdout 专属协议流（SDK Main 亦已改道，双保险）
	sdk.Main(map[string]sdk.Handler{}, sdk.MainOpts{
		OnStream: func(st *sdk.Stream) {
			// 1MB 模式字节（0x00..0xFF 循环，比对全等）。
			payload := make([]byte, 1024*1024)
			for i := range payload {
				payload[i] = byte(i)
			}
			if err := st.Write(payload); err != nil {
				log.Printf("streamplug: write: %v", err)
				return
			}
			_ = st.Close()
		},
	})
}
