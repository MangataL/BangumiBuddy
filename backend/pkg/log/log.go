// Package log 日志库
package log

import "context"

var defaultLogger = NewDefaultZapLogger()

// SetLogger set global logger
func SetLogger(logger *ZapLogger) {
	defaultLogger = logger
}

// Debugf logs to DEBUG log. Arguments are handled in the manner of fmt.Printf.
func Debugf(ctx context.Context, format string, args ...interface{}) {
	defaultLogger.Debugf(ctx, format, args...)
}

// Info logs to INFO log. Arguments are handled in the manner of fmt.Print.
func Info(ctx context.Context, args ...interface{}) {
	defaultLogger.Info(ctx, args...)
}

// Infof logs to INFO log. Arguments are handled in the manner of fmt.Printf.
func Infof(ctx context.Context, format string, args ...interface{}) {
	defaultLogger.Infof(ctx, format, args...)
}

// Warnf logs to WARNING log. Arguments are handled in the manner of fmt.Printf.
func Warnf(ctx context.Context, format string, args ...interface{}) {
	defaultLogger.Warnf(ctx, format, args...)
}

// Error logs to ERROR log. Arguments are handled in the manner of fmt.Print.
func Error(ctx context.Context, args ...interface{}) {
	defaultLogger.Error(ctx, args...)
}

// Errorf logs to ERROR log. Arguments are handled in the manner of fmt.Printf.
func Errorf(ctx context.Context, format string, args ...interface{}) {
	defaultLogger.Errorf(ctx, format, args...)
}

// Fatal logs to FATAL log. Arguments are handled in the manner of fmt.Print.
func Fatal(ctx context.Context, args ...interface{}) {
	defaultLogger.Fatal(ctx, args...)
}

// Fatalf logs to FATAL log. Arguments are handled in the manner of fmt.Printf.
func Fatalf(ctx context.Context, format string, args ...interface{}) {
	defaultLogger.Fatalf(ctx, format, args...)
}

// GetFileName 获取日志文件名
func GetFileName() string {
	return defaultLogger.GetFileName()
}
