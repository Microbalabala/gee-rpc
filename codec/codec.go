package codec

import "io"

type Header struct {
	ServiceMethod string // 服务名和方法名，例如 "Foo.Sum"
	Seq           uint64 // 请求的序号，用来区分不同的请求
	Error         string // 错误信息
}

// Codec
// @Description:抽象编解码接口
type Codec interface {
	// 要想成为Codec，除了实现下面三个方法，还必须实现Close() error
	io.Closer
	// 读取网络上传来的二进制数据，读取并翻译成 Header 结构体
	ReadHeader(*Header) error
	// 读取数据并翻译成具体的请求体/响应体。
	// interface{} 代表任意类型，因为我们不知道用户会传什么类型的参数（可能是字符串，可能是个复杂的结构体）。
	ReadBody(interface{}) error
	// 把写好的 Header 和 Body 打包翻译成二进制，发送到网络里 。
	Write(*Header, interface{}) error
}

type NewCodecFunc func(io.ReadWriteCloser) Codec

// 假设底层直接用 string，后续如果有函数需要接收编码类型：func setupCodec(codecType string)
// 调用者可能会不小心传入任何乱七八糟的字符串，比如 setupCodec("hello_world") 或者 setupCodec("12345")，
// 编译器不会报错，错误只能在程序运行到一半时才引爆。
// 当我们定义了 type Type string 后，如果函数签名是：func setupCodec(codecType Type)，
// 你如果尝试把一个普通的 string 变量传进去，代码在编译阶段就会直接飘红报错。
// 你只能传入预先定义好的常量（比如 GobType），或者显式地进行类型强转 Type("...")。
type Type string

const (
	GobType  Type = "application/gob"
	JsonType Type = "application/json"
)

// 键是类型名，值是创建该类型的构造函数
var NewCodecFuncMap map[Type]NewCodecFunc

// @Title init
// @Description init()需要手动调用，只要这个包被导入，程序启动时它就会自动、优先执行
func init() {
	NewCodecFuncMap = make(map[Type]NewCodecFunc)
	NewCodecFuncMap[GobType] = NewGobCodec
}
