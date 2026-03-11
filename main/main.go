package main

import (
	"fmt"
	"geerpc"
	"log"
	"net"
	"strings"
	"sync"
	"time"
)

// Foo 是我们要注册的 RPC 服务对象
type Foo int

// Sum 是提供给客户端调用的方法
// 注意：必须满足 2个入参(业务参数, 响应指针) 和 1个 error 返回值 的严格条件
func (f *Foo) Sum(args string, reply *string) error {
	log.Printf("服务端内部被调用啦！收到的参数是: %s\n", args)
	// 简单的业务逻辑：把请求里的 "req" 替换成 "resp" 返回
	*reply = strings.Replace(args, "req", "resp", 1)
	return nil
}

func startServer(addr chan string) {
	// 2. 实例化 Foo 并将其注册到 GeeRPC 服务端
	var foo Foo
	if err := geerpc.Register(&foo); err != nil {
		log.Fatal("register error:", err)
	}

	// 启动网络监听
	l, err := net.Listen("tcp", ":0")
	if err != nil {
		log.Fatal("network error:", err)
	}
	log.Println("start rpc server on", l.Addr())
	addr <- l.Addr().String()
	geerpc.Accept(l)
}

func main() {
	log.SetFlags(0)
	addr := make(chan string)

	// 启动服务端协程
	go startServer(addr)

	// 客户端连接
	client, err := geerpc.Dial("tcp", <-addr)
	if err != nil {
		log.Fatal("dialing:", err)
	}
	defer func() { _ = client.Close() }()

	time.Sleep(time.Second)

	// 发起 5 个并发请求
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()

			args := fmt.Sprintf("geerpc req %d", i)
			var reply string

			// 调用远端的 Foo.Sum
			if err := client.Call("Foo.Sum", args, &reply); err != nil {
				log.Fatal("call Foo.Sum error:", err)
			}
			log.Println("reply:", reply)
		}(i)
	}
	wg.Wait()
}
