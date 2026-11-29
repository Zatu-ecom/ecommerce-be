package singleton

import (
	"ecommerce-be/report/repository"
)

type RepositoryFactory struct {
	reportRepository repository.ReportRepository
}

func NewRepositoryFactory() *RepositoryFactory {
	return &RepositoryFactory{
		// No DB handle is injected: repositories resolve db.DB(ctx) per call so
		// they participate in the caller's transaction.
		reportRepository: repository.NewReportRepository(),
	}
}

func (f *RepositoryFactory) GetReportRepository() repository.ReportRepository {
	return f.reportRepository
}
