package platform

import _ "embed"

var (
	// automationLockGraph serializes publications and active graph checks in one live project.
	// automationLockGraph сериализует публикации и проверку графа одного активного проекта.
	//go:embed sql/automation_lock_graph.sql
	automationLockGraph string

	// automationGraph builds the proposed dependency graph without the definition being replaced.
	// automationGraph собирает граф без заменяемого определения.
	//go:embed sql/automation_graph.sql
	automationGraph string

	// automationCreateRule records a dormant draft with no endpoint or inherited permissions.
	// automationCreateRule сохраняет неактивный черновик без адреса и наследуемых полномочий.
	//go:embed sql/automation_create_rule.sql
	automationCreateRule string

	// automationLockRule locks only the project rule before checking its version.
	// automationLockRule блокирует правило проекта до сверки версии.
	//go:embed sql/automation_lock_rule.sql
	automationLockRule string

	// automationSaveRule keeps the previous live definition when storing unreviewed changes.
	// automationSaveRule сохраняет прежнюю действующую ревизию при записи неподтверждённых изменений.
	//go:embed sql/automation_save_rule.sql
	automationSaveRule string

	// automationRotateKey replaces only the credential reference under a stable endpoint.
	// automationRotateKey меняет только ссылку на ключ при стабильном адресе.
	//go:embed sql/automation_rotate_key.sql
	automationRotateKey string

	// automationPublishRule inserts the immutable dependency pins and replaces the current revision in one statement.
	// automationPublishRule записывает неизменяемые зависимости и переключает ревизию одним оператором.
	//go:embed sql/automation_publish_rule.sql
	automationPublishRule string

	// automationChangeState revokes retired endpoint access on archival.
	// automationChangeState отзывает доступ к адресу при архивации.
	//go:embed sql/automation_change_state.sql
	automationChangeState string

	// automationCreateReceiver stores descriptors of protected credentials, never their values.
	// automationCreateReceiver хранит дескрипторы защищённых ключей без значений.
	//go:embed sql/automation_create_receiver.sql
	automationCreateReceiver string

	// automationUpdateReceiver invalidates all previous grants to the old destination and keys.
	// automationUpdateReceiver отменяет допуски по старому назначению и ключам.
	//go:embed sql/automation_update_receiver.sql
	automationUpdateReceiver string

	// automationToggleReceiver applies one explicit state transition without retargeting any pinned branch.
	// automationToggleReceiver меняет состояние без переназначения закреплённых веток.
	//go:embed sql/automation_toggle_receiver.sql
	automationToggleReceiver string

	// automationActiveDelivery prevents changing destination or publication while a network effect may be in flight.
	// automationActiveDelivery защищает назначение и публикацию, пока возможна внешняя запись.
	//go:embed sql/automation_active_delivery.sql
	automationActiveDelivery string
)
