package codec

import (
	"bufio"
	"encoding/gob"
	"io"
	"log"
)

type GobCodec struct {
	// 代表底层的网络连接（比如一条 TCP 连接）
	// io.ReadWriteCloser意味着这个连接可以读、可以写、可以关闭
	conn io.ReadWriteCloser
	// 缓冲区
	buf *bufio.Writer
	// gob 包提供的解码器（把二进制变成 Go 语言对象）
	dec *gob.Decoder
	// gob 包提供的编码器（把 Go 语言对象变成二进制）
	enc *gob.Encoder
}

// 在编译期间，强制编译器检查 *GobCodec 这个指针类型有没有完全实现 Codec 接口里的所有方法 。
// 如果有方法漏写了，代码在编译时就会直接报错，而不是等到运行时才崩溃。
var _ Codec = (*GobCodec)(nil)

func NewGobCodec(conn io.ReadWriteCloser) Codec {
	buf := bufio.NewWriter(conn)
	return &GobCodec{
		conn: conn,
		buf:  buf,
		dec:  gob.NewDecoder(conn),
		enc:  gob.NewEncoder(buf),
	}
}

func (c *GobCodec) ReadHeader(h *Header) error {
	return c.dec.Decode(h)
}

func (c *GobCodec) ReadBody(body interface{}) error {
	return c.dec.Decode(body)
}

func (c *GobCodec) Write(h *Header, body interface{}) (err error) {
	defer func() {
		_ = c.buf.Flush()
		if err != nil {
			_ = c.Close()
		}
	}()
	if err := c.enc.Encode(h); err != nil {
		log.Println("rpc codec: gob error encoding header:", err)
		return err
	}
	if err := c.enc.Encode(body); err != nil {
		log.Println("rpc codec: gob error encoding body:", err)
		return err
	}
	return nil
}

func (c *GobCodec) Close() error {
	return c.conn.Close()
}
