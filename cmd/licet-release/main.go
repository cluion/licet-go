// licet-release 是 licet 的發佈 CLI，給 CI 簽署版本資訊並上傳安裝包
//
//	go install github.com/cluion/licet-go/cmd/licet-release@latest
package main

import (
	"fmt"
	"os"

	"github.com/cluion/licet-go/release"
)

func main() {
	if err := release.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "錯誤：", err)
		os.Exit(1)
	}
}
