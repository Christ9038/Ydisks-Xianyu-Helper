package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

// accountProxyPasswordScope 是代理密码加密的 AAD 作用域；owner 为代理 ID，防止密文在不同代理间被替换。
const accountProxyPasswordScope = "account-proxy-password"

var (
	// ErrAccountProxyInUse 表示代理下仍有账号绑定，不能删除；调用方应先转移账号。
	ErrAccountProxyInUse = errors.New("代理下仍有账号")
	// ErrAccountProxyNameTaken 表示同一管理员下代理名称重复。
	ErrAccountProxyNameTaken = errors.New("代理名称已存在")
)

// AccountProxy 是代理的非敏感视图：永不包含密码明文，只暴露是否已设置密码。
type AccountProxy struct {
	// ID 是代理主键。
	ID int64
	// UserID 是代理所属管理员。
	UserID int64
	// Name 是管理员可读的代理名称，同一管理员下唯一，用作 tab 标题。
	Name string
	// Scheme 是代理协议：http、https 或 socks5。
	Scheme string
	// Host 是代理主机。
	Host string
	// Port 是代理端口。
	Port int
	// Username 是代理认证用户名，可为空。
	Username string
	// HasPassword 表示是否已设置代理密码。
	HasPassword bool
	// AccountCount 是当前绑定到该代理的账号数量。
	AccountCount int
	// AccountIDs 是绑定到该代理的账号 ID（仅 List 填充），供前端按代理分组账号。
	AccountIDs []string
	// LastCheckAt 是最近一次连通性测试的 Unix 秒，0 表示从未测试。
	LastCheckAt int64
	// LastCheckOK 表示最近一次测试是否成功。
	LastCheckOK bool
	// LastCheckIP 是最近一次成功测试观察到的出口 IP。
	LastCheckIP string
	// LastCheckLatencyMS 是最近一次测试耗时（毫秒）。
	LastCheckLatencyMS int
	// LastCheckError 是最近一次失败的脱敏原因。
	LastCheckError string
}

// AccountProxyInput 是创建或更新代理的持久化输入。
type AccountProxyInput struct {
	// UserID 是代理所属管理员。
	UserID int64
	// Name 是代理名称。
	Name string
	// Scheme 是代理协议。
	Scheme string
	// Host 是代理主机。
	Host string
	// Port 是代理端口。
	Port int
	// Username 是认证用户名。
	Username string
	// Password 为 nil 表示保持原密码（更新）或不设密码（创建）；非 nil 表示设置为该值。
	Password *string
	// ClearPassword 为 true 时清空已保存的密码（仅更新时有意义）。
	ClearPassword bool
}

// AccountProxyCheck 是一次连通性测试的结果。
type AccountProxyCheck struct {
	// OK 表示测试成功。
	OK bool
	// IP 是成功时观察到的出口 IP。
	IP string
	// LatencyMS 是耗时毫秒数。
	LatencyMS int
	// Error 是失败的脱敏原因。
	Error string
}

// EgressRoute 是出站路由的内部模型：包含代理明文密码，只允许进入内存路由表，禁止序列化到 HTTP、日志或通知。
type EgressRoute struct {
	// AccountID 是本地账号主键。
	AccountID string
	// Blocked 非空表示该账号的代理绑定无法使用（代理不存在、密码无法解密），出站必须失败而不是直连；值为不含凭证的原因类别。
	Blocked string
	// ProxyID 是代理主键。
	ProxyID int64
	// Scheme、Host、Port 是代理地址。
	Scheme string
	// Host 是代理主机。
	Host string
	// Port 是代理端口。
	Port int
	// Username 是认证用户名。
	Username string
	// Password 是解密后的代理密码，敏感。
	Password string
}

// AccountProxies 是账号代理仓储；并发安全，所有方法使用独立事务。
type AccountProxies struct {
	// DB 是共享数据库连接池。
	DB *sql.DB
	// Dialect 是当前数据库方言。
	Dialect Dialect
	// codec 加解密代理密码。
	codec *secretCodec
}

// accountProxyColumns 是读取代理非敏感字段的统一列清单。
const accountProxyColumns = `p.id,p.user_id,p.name,p.scheme,p.host,p.port,p.username,
	CASE WHEN p.password<>'' THEN 1 ELSE 0 END,
	(SELECT COUNT(*) FROM cookies c WHERE c.proxy_id=p.id),
	p.last_check_at,p.last_check_ok,p.last_check_ip,p.last_check_latency_ms,p.last_check_error`

// rowScanner 抽象 *sql.Row 与 *sql.Rows 的 Scan。
type rowScanner interface {
	// Scan 把当前行复制到 dest。
	Scan(dest ...any) error
}

// scanAccountProxy 按 accountProxyColumns 的顺序读取一行。
func scanAccountProxy(row rowScanner) (AccountProxy, error) {
	// p 是读取结果；hasPassword、lastOK 是 0/1 整数标志位。
	var p AccountProxy
	// hasPassword、lastOK 是 int 类型的待填充变量，由后续流程写入。
	var hasPassword, lastOK int
	// err 保存其失败原因，非空表示 row.Scan 调用失败。
	if err := row.Scan(&p.ID, &p.UserID, &p.Name, &p.Scheme, &p.Host, &p.Port, &p.Username, &hasPassword, &p.AccountCount,
		&p.LastCheckAt, &lastOK, &p.LastCheckIP, &p.LastCheckLatencyMS, &p.LastCheckError); err != nil {
		return AccountProxy{}, err
	}
	p.HasPassword, p.LastCheckOK = hasPassword == 1, lastOK == 1
	return p, nil
}

// List 返回管理员的全部代理（按创建顺序）。
func (a *AccountProxies) List(ctx context.Context, userID int64) ([]AccountProxy, error) {
	// rows、err 是查询结果集。
	rows, err := a.DB.QueryContext(ctx, `SELECT `+accountProxyColumns+` FROM account_proxies p WHERE p.user_id=? ORDER BY p.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// result 累积全部代理。
	result := []AccountProxy{}
	for rows.Next() {
		// item 保存 scanAccountProxy 的返回值；err 保存其失败原因，非空表示 scanAccountProxy 调用失败。
		item, err := scanAccountProxy(rows)
		if err != nil {
			return nil, err
		}
		item.AccountIDs = []string{}
		result = append(result, item)
	}
	// err 保存其失败原因，非空表示 rows.Err 调用失败。
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_ = rows.Close()
	// bound 查询该用户全部已绑定账号，按代理分组填入；不读取任何凭证列。
	bound, err := a.DB.QueryContext(ctx, `SELECT proxy_id,id FROM cookies WHERE user_id=? AND proxy_id IS NOT NULL ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer bound.Close()
	// index 以代理 ID 定位结果切片下标。
	index := make(map[int64]int, len(result))
	// i、item 是遍历 result 时的当前元素，只在本次循环体内使用。
	for i, item := range result {
		index[item.ID] = i
	}
	for bound.Next() {
		// proxyID 是 int64 类型的待填充变量，由后续流程写入。
		var proxyID int64
		// accountID 是 string 类型的待填充变量，由后续流程写入。
		var accountID string
		// err 保存其失败原因，非空表示 bound.Scan 调用失败。
		if err := bound.Scan(&proxyID, &accountID); err != nil {
			return nil, err
		}
		// i、ok 是该代理在结果切片中的下标及其是否存在；不存在的代理（并发删除）直接忽略。
		if i, ok := index[proxyID]; ok {
			result[i].AccountIDs = append(result[i].AccountIDs, accountID)
		}
	}
	return result, bound.Err()
}

// Get 返回管理员名下的一个代理；不存在或不属于该管理员时返回 ErrNotFound。
func (a *AccountProxies) Get(ctx context.Context, userID, proxyID int64) (AccountProxy, error) {
	return a.get(ctx, a.DB, userID, proxyID)
}

// get 在给定执行器（连接池或事务）上读取代理。
func (a *AccountProxies) get(ctx context.Context, exec DBTX, userID, proxyID int64) (AccountProxy, error) {
	// item 保存 scanAccountProxy 的返回值；err 保存其失败原因，非空表示 scanAccountProxy 调用失败。
	item, err := scanAccountProxy(exec.QueryRowContext(ctx, `SELECT `+accountProxyColumns+` FROM account_proxies p WHERE p.id=? AND p.user_id=?`, proxyID, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return AccountProxy{}, ErrNotFound
	}
	return item, err
}

// Create 新建代理，并在同一事务内把 accountIDs 转入该代理；账号必须全部属于该管理员。
func (a *AccountProxies) Create(ctx context.Context, input AccountProxyInput, accountIDs []string) (AccountProxy, error) {
	// tx、err 是单事务：新建、设置加密密码、转入账号要么全部成功要么全部回滚。
	tx, err := a.DB.BeginTx(ctx, nil)
	if err != nil {
		return AccountProxy{}, err
	}
	defer tx.Rollback()
	// id、err 是新代理主键；密码需要 id 作为 AAD，所以先插入空密码再更新。
	id, err := insertReturningID(ctx, tx, a.Dialect,
		`INSERT INTO account_proxies (user_id,name,scheme,host,port,username,password,last_check_error) VALUES (?,?,?,?,?,?,'','')`,
		input.UserID, strings.TrimSpace(input.Name), input.Scheme, input.Host, input.Port, input.Username)
	if err != nil {
		if isNameConflict(err) {
			return AccountProxy{}, ErrAccountProxyNameTaken
		}
		return AccountProxy{}, err
	}
	if input.Password != nil && *input.Password != "" {
		// err 保存其失败原因，非空表示 a.writePassword 调用失败。
		if err := a.writePassword(ctx, tx, id, *input.Password); err != nil {
			return AccountProxy{}, err
		}
	}
	if len(accountIDs) > 0 {
		// err 保存其失败原因，非空表示 a.assign 调用失败。
		if _, err := a.assign(ctx, tx, input.UserID, accountIDs, &id); err != nil {
			return AccountProxy{}, err
		}
	}
	// item 保存 a.get 的返回值；err 保存其失败原因，非空表示 a.get 调用失败。
	item, err := a.get(ctx, tx, input.UserID, id)
	if err != nil {
		return AccountProxy{}, err
	}
	return item, tx.Commit()
}

// writePassword 加密并保存代理密码。
func (a *AccountProxies) writePassword(ctx context.Context, exec DBTX, proxyID int64, password string) error {
	// encrypted、err 是以代理 ID 为 AAD 的密文。
	encrypted, err := a.codec.encrypt(accountProxyPasswordScope, strconv.FormatInt(proxyID, 10), password)
	if err != nil {
		return err
	}
	_, err = exec.ExecContext(ctx, `UPDATE account_proxies SET password=? WHERE id=?`, encrypted, proxyID)
	return err
}

// Update 更新代理参数；Password 为 nil 且未要求清空时保持原密码。
//
// 端点参数变化会使路由失效，调用方（应用层）负责刷新路由并重启受影响账号。
func (a *AccountProxies) Update(ctx context.Context, proxyID int64, input AccountProxyInput) (AccountProxy, error) {
	// tx、err 是更新事务。
	tx, err := a.DB.BeginTx(ctx, nil)
	if err != nil {
		return AccountProxy{}, err
	}
	defer tx.Rollback()
	// res 保存 tx.ExecContext 的返回值；err 保存其失败原因，非空表示 tx.ExecContext 调用失败。
	res, err := tx.ExecContext(ctx, `UPDATE account_proxies SET name=?,scheme=?,host=?,port=?,username=?,
		last_check_at=0,last_check_ok=0,last_check_ip='',last_check_latency_ms=0,last_check_error='',updated_at=CURRENT_TIMESTAMP
		WHERE id=? AND user_id=?`, strings.TrimSpace(input.Name), input.Scheme, input.Host, input.Port, input.Username, proxyID, input.UserID)
	if err != nil {
		if isNameConflict(err) {
			return AccountProxy{}, ErrAccountProxyNameTaken
		}
		return AccountProxy{}, err
	}
	// n 保存 res.RowsAffected 的返回值。
	if n, _ := res.RowsAffected(); n == 0 {
		return AccountProxy{}, ErrNotFound
	}
	switch {
	case input.ClearPassword || strings.TrimSpace(input.Username) == "":
		// 用户名清空时同步清空密码，避免留下“有密码无用户名”的非法组合使路由刷新失败。
		// err 保存其失败原因，非空表示 tx.ExecContext 调用失败。
		if _, err := tx.ExecContext(ctx, `UPDATE account_proxies SET password='' WHERE id=?`, proxyID); err != nil {
			return AccountProxy{}, err
		}
	case input.Password != nil && *input.Password != "": // 空串视为“保持原密码”，清空只能走 ClearPassword
		// err 保存其失败原因，非空表示 a.writePassword 调用失败。
		if err := a.writePassword(ctx, tx, proxyID, *input.Password); err != nil {
			return AccountProxy{}, err
		}
	}
	// item 保存 a.get 的返回值；err 保存其失败原因，非空表示 a.get 调用失败。
	item, err := a.get(ctx, tx, input.UserID, proxyID)
	if err != nil {
		return AccountProxy{}, err
	}
	return item, tx.Commit()
}

// Delete 删除代理；仍有账号绑定时返回 ErrAccountProxyInUse，不会悄悄把账号转回直连。
func (a *AccountProxies) Delete(ctx context.Context, userID, proxyID int64) error {
	// tx、err 是删除事务：先计数再删除，避免并发转入造成悬空引用。
	tx, err := a.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// err 保存其失败原因，非空表示 a.get 调用失败。
	if _, err := a.get(ctx, tx, userID, proxyID); err != nil {
		return err
	}
	// count 是仍绑定该代理的账号数。
	var count int
	// err 保存其失败原因，非空表示 tx.QueryRowContext 调用失败。
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM cookies WHERE proxy_id=?`, proxyID).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return ErrAccountProxyInUse
	}
	// err 保存其失败原因，非空表示 tx.ExecContext 调用失败；外键 RESTRICT 拒绝删除时（并发转入）按“仍有账号”处理。
	if _, err := tx.ExecContext(ctx, `DELETE FROM account_proxies WHERE id=? AND user_id=?`, proxyID, userID); err != nil {
		// recount 是失败后重新统计的绑定账号数，用于区分外键冲突与其他错误。
		var recount int
		if a.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM cookies WHERE proxy_id=?`, proxyID).Scan(&recount) == nil && recount > 0 {
			return ErrAccountProxyInUse
		}
		return err
	}
	// err 保存提交错误；提交阶段的外键冲突同样按“仍有账号”处理。
	if err := tx.Commit(); err != nil {
		// recount 同上。
		var recount int
		if a.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM cookies WHERE proxy_id=?`, proxyID).Scan(&recount) == nil && recount > 0 {
			return ErrAccountProxyInUse
		}
		return err
	}
	return nil
}

// AssignAccounts 把账号批量绑定到代理（proxyID 为 nil 表示转回直连），返回真正发生变化的账号 ID。
//
// 账号和代理必须都属于 userID，否则整体回滚并返回 ErrNotFound（他人的账号与不存在的账号不作区分）。
func (a *AccountProxies) AssignAccounts(ctx context.Context, userID int64, accountIDs []string, proxyID *int64) ([]string, error) {
	// tx、err 是转移事务，保证批量转移的原子性。
	tx, err := a.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// changed 保存 a.assign 的返回值；err 保存其失败原因，非空表示 a.assign 调用失败。
	changed, err := a.assign(ctx, tx, userID, accountIDs, proxyID)
	if err != nil {
		return nil, err
	}
	return changed, tx.Commit()
}

// assign 在事务内完成校验与更新。
func (a *AccountProxies) assign(ctx context.Context, tx DBTX, userID int64, accountIDs []string, proxyID *int64) ([]string, error) {
	if proxyID != nil {
		// err 保存其失败原因，非空表示 a.get 调用失败。
		if _, err := a.get(ctx, tx, userID, *proxyID); err != nil {
			return nil, err
		}
	}
	// unique、seen 去重并保持顺序，避免重复 ID 影响计数校验。
	unique := make([]string, 0, len(accountIDs))
	// seen 保存 make 的返回值。
	seen := make(map[string]struct{}, len(accountIDs))
	// id 是遍历 accountIDs 时的当前元素，只在本次循环体内使用。
	for _, id := range accountIDs {
		// 空白标识不对应任何账号：静默跳过会让调用方看到“成功”而什么都没发生，按账号不存在处理（应用层会先返回 400）。
		if strings.TrimSpace(id) == "" {
			return nil, ErrNotFound
		}
		// dup 表示该账号 ID 是否已出现过；重复 ID 只处理一次。
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	// changed 是代理绑定实际发生变化的账号。
	changed := make([]string, 0, len(unique))
	// id 是遍历 unique 时的当前元素，只在本次循环体内使用。
	for _, id := range unique {
		// owner、current 是账号所属管理员与当前代理绑定。
		var owner int64
		// current 是 sql.NullInt64 类型的待填充变量，由后续流程写入。
		var current sql.NullInt64
		// err 保存其失败原因，非空表示 tx.QueryRowContext 调用失败。
		err := tx.QueryRowContext(ctx, `SELECT user_id,proxy_id FROM cookies WHERE id=?`, id).Scan(&owner, &current)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		if owner != userID {
			// 他人的账号与不存在的账号对调用方不可区分，避免借返回值探测其他管理员名下的账号标识。
			return nil, ErrNotFound
		}
		if (proxyID == nil && !current.Valid) || (proxyID != nil && current.Valid && current.Int64 == *proxyID) {
			continue
		}
		// target 是写入的新绑定值（NULL 表示直连）。
		var target any
		if proxyID != nil {
			target = *proxyID
		}
		// err 保存其失败原因，非空表示 tx.ExecContext 调用失败。
		if _, err := tx.ExecContext(ctx, `UPDATE cookies SET proxy_id=?,updated_at=CURRENT_TIMESTAMP WHERE id=? AND user_id=?`, target, id, userID); err != nil {
			return nil, err
		}
		changed = append(changed, id)
	}
	return changed, nil
}

// AccountIDsForProxy 返回绑定在某代理上的账号 ID（供修改代理后重启受影响账号）。
func (a *AccountProxies) AccountIDsForProxy(ctx context.Context, userID, proxyID int64) ([]string, error) {
	// err 保存其失败原因，非空表示 a.Get 调用失败。
	if _, err := a.Get(ctx, userID, proxyID); err != nil {
		return nil, err
	}
	// rows 保存 a.DB.QueryContext 的返回值；err 保存其失败原因，非空表示 a.DB.QueryContext 调用失败。
	rows, err := a.DB.QueryContext(ctx, `SELECT id FROM cookies WHERE proxy_id=? AND user_id=? ORDER BY id`, proxyID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// ids 累积账号 ID。
	ids := []string{}
	for rows.Next() {
		// id 是 string 类型的待填充变量，由后续流程写入。
		var id string
		// err 保存其失败原因，非空表示 rows.Scan 调用失败。
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ProxyIDForAccount 返回账号绑定的代理 ID；直连返回 nil。不读取任何凭证。
func (a *AccountProxies) ProxyIDForAccount(ctx context.Context, userID int64, accountID string) (*int64, error) {
	// current 是可空的代理绑定列。
	var current sql.NullInt64
	// err 保存其失败原因，非空表示 a.DB.QueryRowContext 调用失败。
	err := a.DB.QueryRowContext(ctx, `SELECT proxy_id FROM cookies WHERE id=? AND user_id=?`, accountID, userID).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil || !current.Valid {
		return nil, err
	}
	return &current.Int64, nil
}

// RecordCheck 保存一次连通性测试结果。
func (a *AccountProxies) RecordCheck(ctx context.Context, userID, proxyID int64, check AccountProxyCheck) error {
	// res 保存 a.DB.ExecContext 的返回值；err 保存其失败原因，非空表示 a.DB.ExecContext 调用失败。
	res, err := a.DB.ExecContext(ctx, `UPDATE account_proxies SET last_check_at=?,last_check_ok=?,last_check_ip=?,last_check_latency_ms=?,last_check_error=? WHERE id=? AND user_id=?`,
		time.Now().Unix(), boolToInt(check.OK), check.IP, check.LatencyMS, check.Error, proxyID, userID)
	if err != nil {
		return err
	}
	// n 保存 res.RowsAffected 的返回值。
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Endpoint 返回代理的完整连接参数（含解密后的密码），仅供连通性测试和扫码会话构造出站客户端。
func (a *AccountProxies) Endpoint(ctx context.Context, userID, proxyID int64) (EgressRoute, error) {
	// route、storedPassword 是读取结果与密文。
	route := EgressRoute{ProxyID: proxyID}
	// storedPassword 是 string 类型的待填充变量，由后续流程写入。
	var storedPassword string
	// err 保存其失败原因，非空表示 a.DB.QueryRowContext 调用失败。
	err := a.DB.QueryRowContext(ctx, `SELECT scheme,host,port,username,password FROM account_proxies WHERE id=? AND user_id=?`, proxyID, userID).
		Scan(&route.Scheme, &route.Host, &route.Port, &route.Username, &storedPassword)
	if errors.Is(err, sql.ErrNoRows) {
		return EgressRoute{}, ErrNotFound
	}
	if err != nil {
		return EgressRoute{}, err
	}
	route.Password, err = a.codec.decrypt(accountProxyPasswordScope, strconv.FormatInt(proxyID, 10), storedPassword)
	return route, err
}

// EgressRoutes 返回全部已绑定代理的账号路由，供路由刷新器整体替换内存路由表。
//
// 不返回 Cookie。单个账号的绑定无法使用（代理已不存在、代理密码无法解密）时该行带 Blocked 原因而不是让整体失败，
// 这样一个坏账号既不会拖垮启动，也不会让其他账号的路由停止更新；只有数据库读取本身失败才返回错误。
func (a *AccountProxies) EgressRoutes(ctx context.Context) ([]EgressRoute, error) {
	// rows、err 是已绑定账号及其代理参数的游标；LEFT JOIN 使悬空绑定也能被发现。
	rows, err := a.DB.QueryContext(ctx, `SELECT c.id,c.proxy_id,p.id,p.scheme,p.host,p.port,p.username,p.password
		FROM cookies c LEFT JOIN account_proxies p ON p.id=c.proxy_id WHERE c.proxy_id IS NOT NULL ORDER BY c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// routes 累积结果。
	routes := []EgressRoute{}
	for rows.Next() {
		// route 是单行结果；boundID 是账号记录的代理主键。
		var route EgressRoute
		// boundID 是账号记录的代理主键。
		var boundID int64
		// foundID、scheme、host、username、storedPassword 是 LEFT JOIN 可能为空的代理列；port 同理。
		var foundID, port sql.NullInt64
		// host 是代理主机名。 scheme 是代理协议。 storedPassword 是库中保存的代理密码密文，解密失败只隔离该账号。 username 是代理认证用户名。
		var scheme, host, username, storedPassword sql.NullString
		// err 保存行扫描错误，非空表示结果集读取失败。
		if err := rows.Scan(&route.AccountID, &boundID, &foundID, &scheme, &host, &port, &username, &storedPassword); err != nil {
			return nil, err
		}
		route.ProxyID = boundID
		if !foundID.Valid {
			route.Blocked = "绑定的代理已不存在"
			routes = append(routes, route)
			continue
		}
		route.Scheme, route.Host, route.Port, route.Username = scheme.String, host.String, int(port.Int64), username.String
		// password、decryptErr 是解密后的代理密码及其错误；解密失败只隔离该账号。
		password, decryptErr := a.codec.decrypt(accountProxyPasswordScope, strconv.FormatInt(boundID, 10), storedPassword.String)
		if decryptErr != nil {
			route.Blocked = "代理密码无法解密"
		} else {
			route.Password = password
		}
		routes = append(routes, route)
	}
	return routes, rows.Err()
}

// migrateLegacyAccountProxies 在启用 XIANYU_DATA_KEY 后把明文代理密码原地加密，并校验已加密行的密钥。
func migrateLegacyAccountProxies(ctx context.Context, tx *sql.Tx, codec *secretCodec) error {
	// rows、err 是带密码的代理行游标。
	rows, err := tx.QueryContext(ctx, `SELECT id,password FROM account_proxies WHERE password<>''`)
	if err != nil {
		return err
	}
	defer rows.Close()
	// legacyPassword 是待迁移行：代理主键与库中当前的密码文本。
	type legacyPassword struct {
		id       int64
		password string
	}
	// pending 保存需要加密或校验的行，先读完再写以免游标占用连接。
	var pending []legacyPassword
	for rows.Next() {
		// row 是 legacyPassword 类型的待填充变量，由后续流程写入。
		var row legacyPassword
		// err 保存其失败原因，非空表示 rows.Scan 调用失败。
		if err := rows.Scan(&row.id, &row.password); err != nil {
			return err
		}
		pending = append(pending, row)
	}
	// err 保存其失败原因，非空表示 rows.Err 调用失败。
	if err := rows.Err(); err != nil {
		return err
	}
	// row 是遍历 pending 时的当前元素，只在本次循环体内使用。
	for _, row := range pending {
		// encrypted 是密文；已加密行同时校验当前密钥。
		encrypted, err := codec.encrypt(accountProxyPasswordScope, strconv.FormatInt(row.id, 10), row.password)
		if err != nil {
			return fmt.Errorf("校验代理 %d 的密码: %w", row.id, err)
		}
		if encrypted != row.password {
			// err 保存其失败原因，非空表示 tx.ExecContext 调用失败。
			if _, err := tx.ExecContext(ctx, `UPDATE account_proxies SET password=? WHERE id=?`, encrypted, row.id); err != nil {
				return err
			}
		}
	}
	return nil
}

// isNameConflict 判断错误是否是代理名称唯一约束冲突；SQLite 只认 UNIQUE 失败，
// 不再把 FOREIGN KEY 或 NOT NULL 等其他约束失败误报成“名称重复”。
func isNameConflict(err error) bool {
	// mysqlErr、pgErr 是 MySQL / Postgres 的结构化错误，按错误码精确判断。
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 1062
	}
	// pgErr 是 Postgres 的结构化错误，23505 表示唯一约束冲突。
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505"
	}
	return strings.Contains(strings.ToLower(err.Error()), "unique constraint failed")
}
