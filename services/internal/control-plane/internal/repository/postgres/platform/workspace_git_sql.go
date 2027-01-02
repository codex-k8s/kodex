package platform

import _ "embed"

// queryGitTransferExecution binds the execution step to typed parameters of the private transfer.
// queryGitTransferExecution связывает шаг execution с типизированными параметрами закрытой передачи.
//
//go:embed sql/git_transfer__execution.sql
var queryGitTransferExecution string

// queryGitTransferInvocation binds the invocation step to typed parameters of the private transfer.
// queryGitTransferInvocation связывает шаг invocation с типизированными параметрами закрытой передачи.
//
//go:embed sql/git_transfer__invocation.sql
var queryGitTransferInvocation string

// queryGitTransferReserve binds the reserve step to typed parameters of the private transfer.
// queryGitTransferReserve связывает шаг reserve с типизированными параметрами закрытой передачи.
//
//go:embed sql/git_transfer__reserve.sql
var queryGitTransferReserve string

// queryGitTransferLock binds the lock step to typed parameters of the private transfer.
// queryGitTransferLock связывает шаг lock с типизированными параметрами закрытой передачи.
//
//go:embed sql/git_transfer__lock.sql
var queryGitTransferLock string

// queryGitTransferInsert binds the insert step to typed parameters of the private transfer.
// queryGitTransferInsert связывает шаг insert с типизированными параметрами закрытой передачи.
//
//go:embed sql/git_transfer__insert.sql
var queryGitTransferInsert string

// queryGitTransferPart binds the part step to typed parameters of the private transfer.
// queryGitTransferPart связывает шаг part с типизированными параметрами закрытой передачи.
//
//go:embed sql/git_transfer__part.sql
var queryGitTransferPart string

// queryGitTransferAdvance binds the advance step to typed parameters of the private transfer.
// queryGitTransferAdvance связывает шаг advance с типизированными параметрами закрытой передачи.
//
//go:embed sql/git_transfer__advance.sql
var queryGitTransferAdvance string

// queryGitTransferPush binds the push step to typed parameters of the private transfer.
// queryGitTransferPush связывает шаг push с типизированными параметрами закрытой передачи.
//
//go:embed sql/git_transfer__push.sql
var queryGitTransferPush string

// queryGitTransferFetch binds the fetch step to typed parameters of the private transfer.
// queryGitTransferFetch связывает шаг fetch с типизированными параметрами закрытой передачи.
//
//go:embed sql/git_transfer__fetch.sql
var queryGitTransferFetch string

// queryGitTransferExpire binds the expire step to typed parameters of the private transfer.
// queryGitTransferExpire связывает шаг expire с типизированными параметрами закрытой передачи.
//
//go:embed sql/git_transfer__expire.sql
var queryGitTransferExpire string

// queryGitTransferGarbage binds the garbage step to typed parameters of the private transfer.
// queryGitTransferGarbage связывает шаг garbage с типизированными параметрами закрытой передачи.
//
//go:embed sql/git_transfer__garbage.sql
var queryGitTransferGarbage string

// queryGitTransferRemove binds the remove step to typed parameters of the private transfer.
// queryGitTransferRemove связывает шаг remove с типизированными параметрами закрытой передачи.
//
//go:embed sql/git_transfer__remove.sql
var queryGitTransferRemove string

// queryGitTransferSweep binds the sweep step to typed parameters of the private transfer.
// queryGitTransferSweep связывает шаг sweep с типизированными параметрами закрытой передачи.
//
//go:embed sql/git_transfer__sweep.sql
var queryGitTransferSweep string
