package sitegen

// This file exposes internals to the external test package only.

// ProcessAvatarForTest exposes processAvatar for external tests.
func ProcessAvatarForTest(data []byte) []byte {
	return processAvatar(data)
}

// AvatarWebPNameForTest exposes avatarWebPName for external tests.
func AvatarWebPNameForTest(name string) string {
	return avatarWebPName(name)
}

// MaxAvatarDimensionForTest exposes maxAvatarDimension for external tests.
const MaxAvatarDimensionForTest = maxAvatarDimension

// ListPageSizeForTest exposes listPageSize for external tests.
const ListPageSizeForTest = listPageSize

// PaginateRowsForTest exposes paginateRows for external tests.
func PaginateRowsForTest[T any](rows []T, page int) ([]T, PaginationForTest) {
	pageRows, nav := paginateRows(rows, page)
	return pageRows, nav
}

// PaginationForTest aliases pagination for external tests.
type PaginationForTest = pagination

// PageFileNameForTest exposes pageFileName for external tests.
func PageFileNameForTest(dirName string, page int) string {
	return pageFileName(dirName, page)
}
