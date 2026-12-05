package main

import (
	"context"
	"fmt"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/spf13/viper"
)

// runRedisCheck 使用与后端相同的 YAML 解析和 Redis 客户端检查外部实例。
func runRedisCheck(args []string) error {
	fs := newFlagSet("redis-check")
	path := fs.String("yml", "", "config.yml 路径")
	if err := fs.Parse(args); err != nil {
		return err
	}
	resolved, err := resolvePath(*path)
	if err != nil {
		return err
	}
	config := viper.New()
	config.SetConfigFile(resolved)
	if err := config.ReadInConfig(); err != nil {
		return fmt.Errorf("无法读取 Redis 配置")
	}
	host := config.GetString("redis.host")
	port := config.GetInt("redis.port")
	if config.GetString("server.cachetype") != "redis" || host == "" || port < 1 || port > 65535 {
		return fmt.Errorf("外接 Redis 需要有效的 server.cachetype=redis、redis.host 和 redis.port")
	}
	addr := fmt.Sprintf("%s:%d", host, port)
	client := redis.NewClient(&redis.Options{
		Addr: addr, Password: config.GetString("redis.password"), DB: config.GetInt("redis.indexdb"),
		DialTimeout: time.Second, ReadTimeout: time.Second, WriteTimeout: time.Second, MaxRetries: -1,
	})
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("外接 Redis %s 连接、认证或 DB 选择失败: %w", addr, err)
	}
	fmt.Println(addr)
	return nil
}
