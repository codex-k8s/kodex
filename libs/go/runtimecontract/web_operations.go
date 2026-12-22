package runtimecontract

// RuntimeWebIntegrationKeys returns catalog selectors for reviewed search and page-reading
// grants. These selectors carry no authority and do not identify the connection or credentials.
// RuntimeWebIntegrationKeys возвращает ключи поиска и чтения страниц проверенных версий.
// Сами ключи прав не дают и не содержат сведений о подключении и реквизитах.
func RuntimeWebIntegrationKeys(grants []RunnerIntegrationGrant) (search, reader string) {
	for _, grant := range grants {
		if !SearchActivityGrant(grant) {
			continue
		}
		switch grant.CapabilityKey {
		case searchCapability:
			search = grant.CapabilityKey
		case readerCapability:
			reader = grant.CapabilityKey
		}
	}
	return search, reader
}
