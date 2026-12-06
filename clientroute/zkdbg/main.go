package main

import (
	"fmt"
	"time"

	"github.com/go-zookeeper/zk"
)

func main() {
	conn, _, err := zk.Connect([]string{"127.0.0.1:2181"}, 10*time.Second)
	if err != nil {
		panic(err)
	}
	defer conn.Close()
	for i := 0; i < 40; i++ {
		children, _, err := conn.Children("/services/loaded-service/instances")
		fmt.Printf("t=%2ds children=%v err=%v\n", i*2, children, err)
		time.Sleep(2 * time.Second)
	}
}
