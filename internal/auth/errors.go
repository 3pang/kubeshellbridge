package auth

import "errors"

var (
	// ErrDenied 表示用户不存在、口令错误或账号已停用。
	ErrDenied = errors.New("denied")
	// ErrLimited 表示该用户名的失败次数已达到上限。
	ErrLimited = errors.New("limited")
)
