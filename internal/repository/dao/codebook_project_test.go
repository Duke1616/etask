package dao

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Duke1616/eiam/pkg/ctxutil"
	"github.com/Duke1616/eiam/pkg/gormx"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type sqlRecorder struct {
	logger.Interface
	statement string
}

func (r *sqlRecorder) Trace(_ context.Context, _ time.Time,
	fc func() (string, int64), _ error) {
	r.statement, _ = fc()
}

func newProjectQueryRecorder(t *testing.T) (*gorm.DB, *sqlRecorder) {
	t.Helper()
	recorder := &sqlRecorder{Interface: logger.Default.LogMode(logger.Info)}
	db, err := gorm.Open(mysql.New(mysql.Config{SkipInitializeWithVersion: true}), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, Logger: recorder,
	})
	require.NoError(t, err)
	require.NoError(t, db.Use(gormx.NewTenantPlugin()))
	return db, recorder
}

func TestCodebookProjectGetByIDIncludesArchivedProjects(t *testing.T) {
	db, recorder := newProjectQueryRecorder(t)
	dao := NewGORMCodebookProjectDAO(db)
	_, err := dao.GetByID(ctxutil.WithTenantID(t.Context(), 9), 7)

	require.NoError(t, err)
	_, whereClause, ok := strings.Cut(recorder.statement, " WHERE ")
	require.True(t, ok, recorder.statement)
	require.Contains(t, whereClause, "tenant_id")
	require.NotContains(t, whereClause, "status")
}

func TestProjectListAndCountFilters(t *testing.T) {
	testCases := []struct {
		name        string
		reference   bool
		keyword     string
		excludeID   int64
		wantFilters []string
	}{
		{name: "普通项目按状态查询", wantFilters: []string{"status = 'NORMAL'"}},
		{name: "普通项目按名称和描述过滤", keyword: "abc", wantFilters: []string{"name LIKE '%abc%'", "description LIKE '%abc%'"}},
		{name: "可引用项目包含已归档项目", reference: true, wantFilters: []string{"TENANT", "NORMAL", "ARCHIVED"}},
		{name: "按关键词查询并排除当前项目", reference: true, keyword: "abc", excludeID: 7, wantFilters: []string{"<> 7", "name LIKE '%abc%'", "description LIKE '%abc%'"}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			db, recorder := newProjectQueryRecorder(t)
			dao := NewGORMCodebookProjectDAO(db)
			var err error
			ctx := ctxutil.WithTenantID(t.Context(), 9)
			if tc.reference {
				_, err = dao.ListReferenceProjects(ctx, tc.keyword, tc.excludeID, 10, 20)
			} else {
				_, err = dao.List(ctx, "NORMAL", tc.keyword, 10, 20)
			}
			require.NoError(t, err)
			_, where, ok := strings.Cut(recorder.statement, " WHERE ")
			require.True(t, ok, recorder.statement)
			filters, order, ok := strings.Cut(where, " ORDER BY ")
			require.True(t, ok, recorder.statement)
			require.Contains(t, order, "LIMIT 20 OFFSET 10")
			require.Contains(t, filters, "tenant_id")
			for _, filter := range tc.wantFilters {
				require.Contains(t, filters, filter)
			}

			if tc.reference {
				_, err = dao.CountReferenceProjects(ctx, tc.keyword, tc.excludeID)
			} else {
				_, err = dao.Count(ctx, "NORMAL", tc.keyword)
			}
			require.NoError(t, err)
			_, countFilters, ok := strings.Cut(recorder.statement, " WHERE ")
			require.True(t, ok, recorder.statement)
			require.Equal(t, filters, countFilters)
		})
	}
}
