package apikey

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeRepository 是隔离测试中记录令牌摘要写入、列表和撤销行为的仓储替身。
type fakeRepository struct {
	// records 保存测试中成功写入的访问令牌摘要。
	records []Record
	// revoked 保存最近一次撤销请求的用户和令牌标识。
	revokedUserID int64
	revokedKeyID  string
	// auditUserID、auditKeyID、auditLimit 记录最近一次审计查询参数。
	auditUserID int64
	auditKeyID  string
	auditLimit  int
}

// Create 保存测试令牌记录，模拟数据库仓储成功写入。
func (repository *fakeRepository) Create(_ context.Context, record Record) error {
	repository.records = append(repository.records, record)
	return nil
}

// List 返回测试仓储中属于指定用户的令牌记录。
func (repository *fakeRepository) List(_ context.Context, userID int64) ([]Record, error) {
	// records 保存属于目标用户的记录副本。
	var records []Record
	// record 是测试仓储中当前检查用户归属的一条令牌记录。
	for _, record := range repository.records {
		if record.UserID == userID {
			records = append(records, record)
		}
	}
	return records, nil
}

// Revoke 记录测试中的撤销调用。
func (repository *fakeRepository) Revoke(_ context.Context, userID int64, keyID string, _ int64) error {
	repository.revokedUserID, repository.revokedKeyID = userID, keyID
	return nil
}

// TestCreateIssuesOneTimeToken 验证签发令牌的随机格式、摘要持久化和权限归一。
func TestCreateIssuesOneTimeToken(t *testing.T) {
	// repository 是记录应用服务写入结果的测试仓储。
	repository := &fakeRepository{}
	// service 是使用测试仓储构造的访问令牌应用服务。
	service, err := NewService(repository)
	if err != nil {
		t.Fatal(err)
	}
	// created 是本次签发得到的一次性明文令牌和非敏感摘要。
	created, err := service.Create(context.Background(), 7, CreateInput{Name: "客服 Agent", Scopes: []string{ScopeChatSend, ScopeChatRead, ScopeChatRead}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created.Token, TokenPrefix) || len(created.Token) <= len(TokenPrefix)+30 {
		t.Fatalf("token format is invalid: %q", created.Token[:len(TokenPrefix)])
	}
	if len(repository.records) != 1 || repository.records[0].TokenHash != HashToken(created.Token) || repository.records[0].TokenHash == created.Token {
		t.Fatalf("repository record does not contain only token hash: %+v", repository.records)
	}
	if len(created.Summary.Scopes) != 2 || created.Summary.Scopes[0] != ScopeChatRead || created.Summary.Scopes[1] != ScopeChatSend {
		t.Fatalf("scopes should be unique and sorted: %+v", created.Summary.Scopes)
	}
	if created.Summary.Prefix != created.Token[:len(TokenPrefix)+8] || created.Summary.ExpiresAt <= created.Summary.CreatedAt {
		t.Fatalf("summary metadata invalid: %+v", created.Summary)
	}
}

// TestCreateRejectsInvalidScopeAndInput 验证未知权限、空权限、超长名称和无效有效期均被拒绝。
func TestCreateRejectsInvalidScopeAndInput(t *testing.T) {
	// service 是使用测试仓储构造的访问令牌应用服务。
	service, err := NewService(&fakeRepository{})
	if err != nil {
		t.Fatal(err)
	}
	// cases 是需要拒绝的非法创建请求。
	cases := []CreateInput{
		{Name: "无权限", Scopes: nil},
		{Name: "未知权限", Scopes: []string{"admin:*"}},
		{Name: strings.Repeat("长", MaxNameRunes+1), Scopes: []string{ScopeItemsRead}},
		{Name: "有效期过长", Scopes: []string{ScopeItemsRead}, ExpiresInDays: MaxExpiryDays + 1},
	}
	// input 是当前需要验证会被应用服务拒绝的非法创建请求。
	for _, input := range cases {
		// err 是当前非法权限、名称或有效期被应用服务拒绝时的业务错误。
		if _, err := service.Create(context.Background(), 1, input); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("input %+v should be invalid, err=%v", input, err)
		}
	}
}

// TestListAndRevokeAreUserScoped 验证列表只返回摘要且撤销操作携带当前用户归属。
func TestListAndRevokeAreUserScoped(t *testing.T) {
	// repository 是记录令牌创建和撤销的测试仓储。
	repository := &fakeRepository{}
	// service 是使用测试仓储构造的访问令牌应用服务。
	service, err := NewService(repository)
	if err != nil {
		t.Fatal(err)
	}
	// created 是用户 9 签发的访问令牌。
	created, err := service.Create(context.Background(), 9, CreateInput{Name: "只读", Scopes: []string{ScopeItemsRead}})
	if err != nil {
		t.Fatal(err)
	}
	// summaries 是用户 9 的管理列表。
	summaries, err := service.List(context.Background(), 9)
	if err != nil || len(summaries) != 1 || summaries[0].ID != created.Summary.ID {
		t.Fatalf("summaries=%+v err=%v", summaries, err)
	}
	// err 是按用户归属撤销已签发令牌时的应用错误。
	if err := service.Revoke(context.Background(), 9, created.Summary.ID); err != nil {
		t.Fatal(err)
	}
	if repository.revokedUserID != 9 || repository.revokedKeyID != created.Summary.ID {
		t.Fatalf("revoke ownership mismatch: user=%d key=%s", repository.revokedUserID, repository.revokedKeyID)
	}
}

// ListAudit 返回预置审计条目，并记录收到的归属与条数。
func (repository *fakeRepository) ListAudit(_ context.Context, userID int64, keyID string, limit int) ([]AuditEntry, error) {
	repository.auditUserID, repository.auditKeyID, repository.auditLimit = userID, keyID, limit
	return []AuditEntry{{ID: 1, Method: "POST", Path: "/x", Status: 200}}, nil
}

// TestWriteLimitAndAudit 覆盖写预算默认值、不限、冲突、越界拒绝和审计读取。
func TestWriteLimitAndAudit(t *testing.T) {
	// repository 记录写入与查询参数。
	repository := &fakeRepository{}
	// service 是被测应用服务。
	service, err := NewService(repository)
	if err != nil {
		t.Fatal(err)
	}
	// limit、want 分别是请求上限与期望落库值；want 为 0 表示应拒绝。
	for limit, want := range map[int]int{0: DefaultWriteLimitPerHour, 10: 10, MaxWriteLimitPerHour: MaxWriteLimitPerHour, -1: 0, MaxWriteLimitPerHour + 1: 0} {
		// created、createErr 是签发结果。
		created, createErr := service.Create(context.Background(), 1, CreateInput{Name: "n", Scopes: []string{ScopeItemsRead}, WriteLimitPerHour: limit})
		if want == 0 {
			if !errors.Is(createErr, ErrInvalidInput) {
				t.Errorf("limit %d: err=%v", limit, createErr)
			}
		} else if createErr != nil || created.Summary.WriteLimitPerHour != want {
			t.Errorf("limit %d: %+v %v", limit, created.Summary, createErr)
		}
	}
	// unlimited、createErr 是显式选择不限时的签发结果和错误。
	unlimited, createErr := service.Create(context.Background(), 1, CreateInput{Name: "不限", Scopes: []string{ScopeItemsRead}, UnlimitedWrites: true})
	if createErr != nil || unlimited.Summary.WriteLimitPerHour != 0 || repository.records[len(repository.records)-1].WriteLimitPerHour != 0 {
		t.Fatalf("unlimited write budget: %+v %v", unlimited.Summary, createErr)
	}
	// createErr 是同时提交固定上限和不限选项时的校验错误。
	if _, createErr = service.Create(context.Background(), 1, CreateInput{Name: "冲突", Scopes: []string{ScopeItemsRead}, UnlimitedWrites: true, WriteLimitPerHour: 60}); !errors.Is(createErr, ErrInvalidInput) {
		t.Errorf("conflicting write budget: %v", createErr)
	}
	// entries、auditErr 是审计读取结果。
	entries, auditErr := service.Audit(context.Background(), 7, " key ", 0)
	if auditErr != nil || len(entries) != 1 || repository.auditUserID != 7 || repository.auditKeyID != "key" || repository.auditLimit != MaxAuditEntries {
		t.Fatalf("audit: %+v %v %+v", entries, auditErr, repository)
	}
	if _, auditErr = service.Audit(context.Background(), 7, " ", 5); !errors.Is(auditErr, ErrInvalidInput) {
		t.Fatalf("blank key: %v", auditErr)
	}
	if _, auditErr = service.Audit(context.Background(), 0, "k", 5); !errors.Is(auditErr, ErrInvalidUser) {
		t.Fatalf("invalid user: %v", auditErr)
	}
}
