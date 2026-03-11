package geerpc

import (
	"encoding/json"
	"errors"
	"geerpc/codec"
	"io"
	"log"
	"net"
	"reflect"
	"strings"
	"sync"
)

// 用来标识 GeeRPC 请求的特殊数字，防止别的协议误连过来报错
const MagicNumber = 0x3bef5c

// invalidRequest is a placeholder for response argv when error occurs
var invalidRequest = struct{}{}

type Option struct {
	MagicNumber int        // MagicNumber marks this's a geerpc request
	CodecType   codec.Type // client may choose different Codec to encode body
}

var DefaultOption = &Option{
	MagicNumber: MagicNumber,
	CodecType:   codec.GobType,
}

// Server 代表一个 RPC 服务端
type Server struct {
	serviceMap sync.Map // 存储所有注册的服务
}

func NewServer() *Server {
	return &Server{}
}

var DefaultServer = NewServer()

// Register 是暴露给外部的快捷包装函数
// 它底层实际上是把服务注册到了 DefaultServer 里面
func Register(rcvr interface{}) error {
	return DefaultServer.Register(rcvr)
}

// 死循环阻塞，只要有客户端进来了，就开一个协程去接待
func (server *Server) Accept(lis net.Listener) {
	for {
		// 阻塞等待客户端建立连接
		conn, err := lis.Accept()
		if err != nil {
			log.Println("rpc server:accept error", err)
			return
		}
		// 只要连上一个客户端，立刻开一个并发协程去处理这个客户端的请求
		go server.ServeConn(conn)
	}
}

// ServeConn 负责在单个连接上提供服务
// 它会一直阻塞，直到客户端主动挂断连接
func (server *Server) ServeConn(conn io.ReadWriteCloser) {
	// 无论如何，最后一定要记得关闭连接
	defer func() { _ = conn.Close() }()

	var opt Option
	// 1. 协议协商（对暗号）：读取客户端发过来的 Option (JSON格式)
	if err := json.NewDecoder(conn).Decode(&opt); err != nil {
		log.Println("rpc server: options error: ", err)
		return
	}
	// 2. 校验魔数：判断是不是我们 GeeRPC 的合法请求
	if opt.MagicNumber != MagicNumber {
		log.Printf("rpc server: invalid magic number %x", opt.MagicNumber)
		return
	}
	// 3. 寻找翻译官：根据客户端指定的编解码类型，找到对应的构造函数
	f := codec.NewCodecFuncMap[opt.CodecType]
	if f == nil {
		log.Printf("rpc server: invalid codec type %s", opt.CodecType)
		return
	}

	// 4. 把底层连接包装成 Codec（翻译官），进入真正的服务循环
	server.serveCodec(f(conn))
}

// serveCodec 是处理单个连接上所有 RPC 请求的主循环
func (server *Server) serveCodec(cc codec.Codec) {
	// sending 锁：保证服务端给客户端回消息时，报文不会交织错乱
	sending := new(sync.Mutex)
	// wg：用来等待这个连接上所有的并发请求都处理完毕
	wg := new(sync.WaitGroup)

	for {
		// 1. 读取请求
		req, err := server.readRequest(cc)
		if err != nil {
			if req == nil {
				break // 如果 req 是 nil，说明连 Header 都没读出来（可能是连接断了），直接退出循环
			}
			// 如果读出了一部分，把错误信息写进 Header 返回给客户端
			req.h.Error = err.Error()
			server.sendResponse(cc, req.h, invalidRequest, sending)
			continue
		}

		// 2. 每收到一个正确的请求，就开启一个独立的协程去处理！
		wg.Add(1)
		go server.handleRequest(cc, req, sending, wg)
	}

	// 3. 如果走出了 for 循环（比如客户端断开了连接），要等所有正在处理的请求都算完
	wg.Wait()
	_ = cc.Close()
}

// 暴露给用户的顶层函数
func Accept(lis net.Listener) {
	DefaultServer.Accept(lis)
}

// Register 注册服务：把接收者的所有方法发布在 server 中
func (server *Server) Register(rcvr interface{}) error {
	s := newService(rcvr)
	// LoadOrStore 是并发安全的，防止同一个服务被注册两次
	if _, dup := server.serviceMap.LoadOrStore(s.name, s); dup {
		return errors.New("rpc: service already defined: " + s.name)
	}
	return nil
}

// findService 查找服务：根据请求的 "Service.Method" 找到对应的方法
func (server *Server) findService(serviceMethod string) (svc *service, mtype *methodType, err error) {
	dot := strings.LastIndex(serviceMethod, ".")
	if dot < 0 {
		err = errors.New("rpc server: service/method request ill-formed: " + serviceMethod)
		return
	}
	// 分割出服务名和方法名，比如 "Foo" 和 "Sum"
	serviceName, methodName := serviceMethod[:dot], serviceMethod[dot+1:]
	svci, ok := server.serviceMap.Load(serviceName)
	if !ok {
		err = errors.New("rpc server: can't find service " + serviceName)
		return
	}
	svc = svci.(*service)
	mtype = svc.method[methodName]
	if mtype == nil {
		err = errors.New("rpc server: can't find method " + methodName)
	}
	return
}

type request struct {
	h            *codec.Header // header of request
	argv, replyv reflect.Value // 请求和响应的参数
	mtype        *methodType   // 方法信息
	svc          *service      // 服务信息
}

func (server *Server) readRequest(cc codec.Codec) (*request, error) {
	h, err := server.readRequestHeader(cc)
	if err != nil {
		return nil, err
	}
	req := &request{h: h}
	// 1. 查找服务：拿着请求头里的 "Foo.Sum" 去找对应的方法
	req.svc, req.mtype, err = server.findService(h.ServiceMethod)
	if err != nil {
		return req, err
	}
	// 2. 动态创建参数实例 通过反射造出空的入参和出参
	req.argv = req.mtype.newArgv()
	req.replyv = req.mtype.newReplyv()
	// 确保传给ReadBody的是指针类型
	argvi := req.argv.Interface()
	if req.argv.Type().Kind() != reflect.Ptr {
		argvi = req.argv.Addr().Interface()
	}
	// 3. 将网络流解码到刚创建的业务参数实例中
	if err = cc.ReadBody(argvi); err != nil {
		log.Println("rpc server:read body err:", err)
		return req, err
	}
	return req, nil
}

func (server *Server) handleRequest(cc codec.Codec, req *request, sending *sync.Mutex, wg *sync.WaitGroup) {
	defer wg.Done()
	// 4. 反射调用 真正执行业务代码
	err := req.svc.call(req.mtype, req.argv, req.replyv)
	if err != nil {
		req.h.Error = err.Error()
		server.sendResponse(cc, req.h, invalidRequest, sending)
		return
	}
	// 5. 响应客户端 将结果通过codec编码后发回网络
	server.sendResponse(cc, req.h, req.replyv.Interface(), sending)
}

// readRequestHeader 读取请求的消息头
func (server *Server) readRequestHeader(cc codec.Codec) (*codec.Header, error) {
	var h codec.Header
	if err := cc.ReadHeader(&h); err != nil {
		// 如果不是因为连接正常关闭（EOF）导致的错误，就打印日志
		if err != io.EOF && err != io.ErrUnexpectedEOF {
			log.Println("rpc server:read header error:", err)
		}
		return nil, err
	}
	return &h, nil
}

// 发送响应给客户端
func (server *Server) sendResponse(cc codec.Codec, h *codec.Header, body interface{}, sending *sync.Mutex) {
	sending.Lock()
	defer sending.Unlock()
	if err := cc.Write(h, body); err != nil {
		log.Println("rpc server:write response error:", err)
	}
}
