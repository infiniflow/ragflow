package migration

func init() {
	register("Create bot execution access settings", migrateBotExecutionAccess)
}
