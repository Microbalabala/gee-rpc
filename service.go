package geerpc

import (
	"go/ast"
	"log"
	"reflect"
	"sync/atomic"
)

// methodType 包含了某一个方法的所有信息
type methodType struct {
	method    reflect.Method // 方法本身，包含了方法的名字、输入输出类型等
	ArgType   reflect.Type   // 第一个参数的类型（请求参数）
	ReplyType reflect.Type   // 第二个参数的类型（返回值）
	numCalls  uint64         // 统计这个方法被调用了多少次
}

// service 包含了一个结构体的所有信息
type service struct {
	name   string                 // 结构体的名字，例如 "Foo"
	typ    reflect.Type           // 结构体的类型	例如注册了 &Foo{}，s.typ 代表 *main.Foo 这个类型本身
	rcvr   reflect.Value          // 结构体的实例本身，调用方法时需要它作为第0个参数（接收者）
	method map[string]*methodType // 存这个结构体里所有符合 RPC 条件的方法，key是方法名 "Sum"
}

// newService 构造函数：传进来一个任意对象 rcvr (比如 &foo)，返回解析好的 service
func newService(rcvr interface{}) *service {
	s := new(service)
	s.rcvr = reflect.ValueOf(rcvr) // 把实例转成反射值
	// 如果 rcvr 是指针，Indirect 会拿到它指向的那个具体的值。
	// 如果不是指针：它会原样返回这个值，不做任何处理。
	// 然后 .Type().Name() 获取结构体的名字，比如 "Foo"。
	s.name = reflect.Indirect(s.rcvr).Type().Name()
	s.typ = reflect.TypeOf(rcvr)

	// 检查名字是否由大写字母开头（是否导出），Go语言中非导出的名称外部无法访问
	if !ast.IsExported(s.name) {
		log.Fatalf("rpc server: %s is not a valid service name", s.name)
	}
	s.registerMethods() // 扫描里面的方法
	return s
}

// 自动把符合 RPC 规则的方法找出来
func (s *service) registerMethods() {
	s.method = make(map[string]*methodType)
	// 遍历这个结构体所有的方法
	for i := 0; i < s.typ.NumMethod(); i++ {
		method := s.typ.Method(i)
		mType := method.Type

		// 过滤条件：必须有3个输入参数（self, arg, reply），1个返回值（error）
		// 为什么是3个入参？因为在反射里，第0个参数是结构体实例自己
		// 格式：func (t *T) MethodName(argType T1, replyType *T2) error
		if mType.NumIn() != 3 || mType.NumOut() != 1 {
			continue
		}
		// 过滤条件：返回值必须是 error 类型
		if mType.Out(0) != reflect.TypeOf((*error)(nil)).Elem() {
			continue
		}
		// 拿到参数类型和返回值类型
		argType, replyType := mType.In(1), mType.In(2)
		// 过滤条件：参数必须是导出类型（首字母大写）或内置类型
		if !isExportedOrBuiltinType(argType) || !isExportedOrBuiltinType(replyType) {
			continue
		}

		// 注册成功，存入 map
		s.method[method.Name] = &methodType{
			method:    method,
			ArgType:   argType,
			ReplyType: replyType,
		}
		log.Printf("rpc server: register %s.%s\n", s.name, method.Name)
	}
}

// 执行对应的方法
func (s *service) call(m *methodType, argv, replyv reflect.Value) error {
	atomic.AddUint64(&m.numCalls, 1) // 调用次数 +1
	f := m.method.Func               // 拿到函数指针

	// f.Call 允许我们传入一个 []reflect.Value 参数列表来动态执行函数
	// s.rcvr 是结构体实例（比如 foo 对象），argv 是参数，replyv 是返回值容器
	returnValues := f.Call([]reflect.Value{s.rcvr, argv, replyv})

	// 处理返回值 error
	if errInter := returnValues[0].Interface(); errInter != nil {
		return errInter.(error)
	}
	return nil
}

// NumCalls 获取调用次数
func (m *methodType) NumCalls() uint64 {
	// 因为 RPC 是并发的，多个协程可能同时访问这个计数器。
	// 使用 atomic 原子操作可以保证读取是线程安全的，不会读到脏数据。
	return atomic.LoadUint64(&m.numCalls)
}

// newArgv 创建参数实例
func (m *methodType) newArgv() reflect.Value {
	var argv reflect.Value
	// 根据参数类型是否为指针来决定不同的创建策略
	// Kind() 判断这个类型到底是什么（比如是 Int, Struct 还是 Pointer）。
	if m.ArgType.Kind() == reflect.Ptr {
		argv = reflect.New(m.ArgType.Elem())
	} else {
		argv = reflect.New(m.ArgType).Elem()
	}
	return argv
}

// newReplyv 创建返回值实例
func (m *methodType) newReplyv() reflect.Value {
	// 返回值必须是指针类型，因为要修改它传回给客户端（Map 和 Slice 比较特殊，本身就是引用）
	replyv := reflect.New(m.ReplyType.Elem())
	// map和slice需要初始化才能使用
	switch m.ReplyType.Elem().Kind() {
	case reflect.Map:
		// 反射中，.Elem() 类似于对指针取值 *ptr。
		// .Set() 是给这个反射值赋值。
		replyv.Elem().Set(reflect.MakeMap(m.ReplyType.Elem()))
	case reflect.Slice:
		replyv.Elem().Set(reflect.MakeSlice(m.ReplyType.Elem(), 0, 0))
	}
	return replyv
}

// 辅助函数：判断类型是否是导出的
func isExportedOrBuiltinType(t reflect.Type) bool {
	return ast.IsExported(t.Name()) || t.PkgPath() == ""
}
