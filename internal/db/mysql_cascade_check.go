package db

import (
	"context"
	"database/sql"
	"log/slog"
	"strings"
)

// warnUnsafeMySQLCascade 在 MySQL 由 SQL 层处理外键时记录警告。
// 上游缺陷 #121367 会让多级级联只清理第一条父记录的下级数据，该变量只能在数据库启动时设置，
// 应用无法代为修改；查询失败不影响启动。
func warnUnsafeMySQLCascade(ctx context.Context, database *sql.DB) {
	// name、value 是变量名与取值；8.4 及 MariaDB 没有该变量。
	var name, value string
	// err 在变量不存在时为 sql.ErrNoRows。
	err := database.QueryRowContext(ctx, `SHOW GLOBAL VARIABLES LIKE 'innodb_native_foreign_keys'`).Scan(&name, &value)
	if err == nil && unsafeMySQLForeignKeyMode(value) {
		slog.WarnContext(ctx, "MySQL 的外键级联可能遗留孤儿数据，请设置 innodb_native_foreign_keys=ON 后重启数据库，或改用 MySQL 8.4",
			slog.String("variable", "innodb_native_foreign_keys"), slog.String("value", value))
	}
}

// unsafeMySQLForeignKeyMode 判断 innodb_native_foreign_keys 的取值是否表示外键由 SQL 层处理。
func unsafeMySQLForeignKeyMode(value string) bool {
	return strings.EqualFold(value, "OFF") || value == "0"
}
