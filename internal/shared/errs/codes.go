package errs

// Error codes are catalogue keys under errors.* in locales/*.json. The SPA
// renders t("errors."+code, params); the English message string stays on the
// wire unchanged. Every code the backend can emit is registered in AllCodes —
// the i18ntest guard asserts a two-way match with the catalogues.
const (
	CodeIsBlank            = "common.is_blank"
	CodeInvalidChoice      = "common.invalid_choice"
	CodeInvalidFormat      = "common.invalid_format"
	CodeInvalidUUID        = "common.invalid_uuid"
	CodeInvalidEmail       = "common.invalid_email"
	CodeTooLong            = "common.too_long"
	CodeTooShort           = "common.too_short"
	CodeOutOfRange         = "common.out_of_range"
	CodeTooManyAttempts    = "common.too_many_attempts"
	CodeReadonlyAccess     = "common.readonly_access"
	CodeInvalidCredentials = "auth.invalid_credentials"

	// Shared across features (identical English text at more than one call
	// site) — see CLAUDE.md's "distinct English message -> distinct code"
	// rule and its "don't mint per-feature duplicates for IDENTICAL English
	// text" carve-out.
	CodeOperationLocked       = "common.operation_locked"
	CodeInvalidDatetimeFormat = "common.invalid_datetime_format"
	CodeInvalidDatetime       = "common.invalid_datetime"
	CodeIconRequired          = "common.icon_required"
	CodeFolderNameLength      = "common.folder_name_length"
	CodeInvalidCurrencyCode   = "common.invalid_currency_code"
	CodeInvalidID             = "common.invalid_id"

	CodeAccountNameLength          = "account.name_length"
	CodeAccountListEmpty           = "account.list_empty"
	CodeAccountFolderListEmpty     = "account.folder_list_empty"
	CodeAccountFolderAlreadyExists = "account.folder_already_exists"
	CodeAccountKindInvalid         = "account.kind_invalid"
	CodeAccountLimitNotAllowed     = "account.limit_not_allowed"
	CodeAccountLimitInvalid        = "account.limit_invalid"

	CodeBudgetNameLength                = "budget.name_length"
	CodeBudgetEnvelopeNameLength        = "budget.envelope_name_length"
	CodeBudgetInvalidElementTypeAlias   = "budget.invalid_element_type_alias"
	CodeBudgetInvalidRoleAlias          = "budget.invalid_role_alias"
	CodeBudgetTransactionFilterRequired = "budget.transaction_filter_required"
	CodeBudgetEnvelopeSideMixed         = "budget.envelope_side_mixed"
	CodeBudgetFolderSideMixed           = "budget.folder_side_mixed"
	CodeBudgetEnvelopeMemberNotCategory = "budget.envelope_member_not_category"
	CodeBudgetSavingsFolderNotAllowed   = "budget.savings_folder_not_allowed"
	CodeBudgetElementHasDebt            = "budget.element_has_debt"
	CodeBudgetAccountNotRemovable       = "budget.account_not_removable"
	CodeBudgetSavingsAccountNotMember   = "budget.savings_account_not_member"
	CodeBudgetSavingsRemovalUnconfirmed = "budget.savings_removal_unconfirmed"
	CodeBudgetAccountsRequired          = "budget.accounts_required"
	CodeBudgetArchived                  = "budget.archived"
	CodeBudgetEndBeforeStart            = "budget.end_before_start"
	CodeBudgetInvalidPeriodStartDay     = "budget.invalid_period_start_day"
	CodeBudgetCommentNotFound           = "budget.comment_not_found"
	CodeBudgetCommentForbidden          = "budget.comment_forbidden"
	CodeBudgetIDInUse                   = "budget.id_in_use"

	CodeCategoryNameLength     = "category.name_length"
	CodeCategoryTypeInvalid    = "category.type_invalid"
	CodeCategoryNotFound       = "category.not_found"
	CodeCategoryCannotBeMerged = "category.cannot_be_merged"
	CodeCategoryListEmpty      = "category.list_empty"

	CodeConnectionInvalidUUID      = "connection.invalid_uuid"
	CodeConnectionInvalidRoleAlias = "connection.invalid_role_alias"
	CodeConnectionInvalidCode      = "connection.invalid_code"
	CodeConnectionInvitingYourself = "connection.inviting_yourself"
	CodeConnectionDeletingYourself = "connection.deleting_yourself"
	CodeConnectionInviteNotFound   = "connection.invite_not_found"

	CodePayeeNameLength     = "payee.name_length"
	CodePayeeAlreadyExists  = "payee.already_exists"
	CodePayeeCannotBeMerged = "payee.cannot_be_merged"
	CodePayeeListEmpty      = "payee.list_empty"

	CodeTagNameLength     = "tag.name_length"
	CodeTagAlreadyExists  = "tag.already_exists"
	CodeTagCannotBeMerged = "tag.cannot_be_merged"
	CodeTagListEmpty      = "tag.list_empty"

	CodeLabelNameLength     = "label.name_length"
	CodeLabelCannotBeMerged = "label.cannot_be_merged"
	CodeLabelListEmpty      = "label.list_empty"

	CodeCurrencyAlreadyExists       = "currency.already_exists"
	CodeCurrencyNameLength          = "currency.name_length"
	CodeCurrencySymbolLength        = "currency.symbol_length"
	CodeCurrencyFractionDigitsRange = "currency.fraction_digits_range"
	CodeCurrencyRateInvalid         = "currency.rate_invalid"
	CodeCurrencyNotAvailable        = "currency.not_available"
	CodeCurrencyInUse               = "currency.in_use"
	CodeCurrencyBaseImmutable       = "currency.base_immutable"
	CodeCurrencyCannotBeHidden      = "currency.cannot_be_hidden"
	CodeCurrencyRateRangeOrder      = "currency.rate_range_order"
	CodeCurrencyRateRangeTooLong    = "currency.rate_range_too_long"

	CodeTokenNameLength            = "token.name_length"
	CodeTokenInvalidExpirationDate = "token.invalid_expiration_date"
	CodeTokenExpirationInFuture    = "token.expiration_in_future"
	CodeTokenRetentionNegative     = "token.retention_negative"

	CodeTransactionAccountNotAvailable  = "transaction.account_not_available"
	CodeTransactionItemNotAvailable     = "transaction.item_not_available"
	CodeTransactionInvalidImportFile    = "transaction.invalid_import_file"
	CodeTransactionTooManyLabels        = "transaction.too_many_labels"
	CodeTransactionAccountDeleted       = "transaction.account_deleted"
	CodeTransactionCategoryTypeMismatch = "transaction.category_type_mismatch"
	CodeTransactionDayChanged           = "transaction.day_changed"
	CodeTransactionCannotMove           = "transaction.cannot_move"
	CodeTransactionStatementUnavailable = "transaction.statement_unavailable"
	CodeTransactionStatementUnreadable  = "transaction.statement_unreadable"
	CodeTransactionStatementUnsupported = "transaction.statement_unsupported"

	CodeRecurringCompleted             = "recurring.completed"
	CodeRecurringEndsBeforeNextPayment = "recurring.ends_before_next_payment"
	CodeRecurringOccurrenceMoved       = "recurring.occurrence_moved"

	CodeUserReportPeriodInvalid       = "user.report_period_invalid"
	CodeUserLanguageInvalid           = "user.language_invalid"
	CodeUserAlreadyExists             = "user.already_exists"
	CodeUserRegistrationDisabled      = "user.registration_disabled"
	CodeUserPasswordIncorrect         = "user.password_incorrect"
	CodeUserResetPasswordError        = "user.reset_password_error"
	CodeUserResetCodeExpired          = "user.reset_code_expired"
	CodeUserEmailVerificationRequired = "user.email_verification_required"
	CodeUserVerificationCodeInvalid   = "user.verification_code_invalid"
	CodeUserVerificationCodeExpired   = "user.verification_code_expired"
	CodeUserEmailUnchanged            = "user.email_unchanged"
	CodeUserPasswordLoginDisabled     = "user.password_login_disabled"
	CodeUserDeletionAlreadyMarked     = "user.deletion_already_marked"
	CodeUserDeletionNotMarked         = "user.deletion_not_marked"

	CodeOnboardingHandoffPending = "onboarding.handoff_pending"

	CodeImportSourceNotFound        = "import.source_not_found"
	CodeImportProviderUnsupported   = "import.provider_unsupported"
	CodeImportAccountLinkExists     = "import.account_link_exists"
	CodeImportCurrencyMismatch      = "import.currency_mismatch"
	CodeImportLinkNotQueued         = "import.link_not_queued"
	CodeImportLinkNotSkipped        = "import.link_not_skipped"
	CodeImportEventNotFailed        = "import.event_not_failed"
	CodeImportLinkNotDeleted        = "import.link_not_deleted"
	CodeImportSetupTokenRejected    = "import.setup_token_rejected"
	CodeImportBridgeTokenRejected   = "import.bridge_token_rejected"
	CodeImportProviderUnavailable   = "import.provider_unavailable"
	CodeImportSyncRangeInvalid      = "import.sync_range_invalid"
	CodeImportAccessUrlInvalid      = "import.access_url_invalid"
	CodeImportRuleSkipNotApplicable = "import.rule_skip_not_applicable"
	CodeImportBridgeConnectionEnded = "import.bridge_connection_ended"
	CodeImportCredentialKeyChanged  = "import.credential_key_changed"
	CodeImportCredentialKeyRequired = "import.credential_key_required"
	CodeImportBridgeNeedsUser       = "import.bridge_needs_user"
	CodeImportBridgeSignInAgain     = "import.bridge_sign_in_again"
	CodeImportBridgeUnsupported     = "import.bridge_unsupported"
	CodeOAuthProviderNotConfigured  = "oauth.provider_not_configured"
	CodeOAuthHandoffInvalid         = "oauth.handoff_invalid"
	CodeOAuthLastIdentity           = "oauth.last_identity"
	CodeOAuthIdentityNotFound       = "oauth.identity_not_found"
	CodeOAuthLinkInvalid            = "oauth.link_invalid"
	CodeOAuthIdentityTaken          = "oauth.identity_taken"
	CodeOAuthProviderAlreadyLinked  = "oauth.provider_already_linked"
	CodeOAuthLastSignInMethod       = "oauth.last_sign_in_method"

	CodeDebtPaymentsDontCover           = "debt.payments_dont_cover"
	CodeDebtElementNotEligible          = "debt.element_not_eligible"
	CodeDebtElementHasDebt              = "debt.element_has_debt"
	CodeDebtStartBeforePreviousEnd      = "debt.start_before_previous_end"
	CodeDebtCannotReopen                = "debt.cannot_reopen"
	CodeDebtPaidOff                     = "debt.paid_off"
	CodeDebtLastPaymentBeforeStart      = "debt.last_payment_before_start"
	CodeDebtStartInFuture               = "debt.start_in_future"
	CodeDebtNotSetUp                    = "debt.not_set_up"
	CodeDebtConflictsWithReconciliation = "debt.conflicts_with_reconciliation"
	CodeDebtConflictsWithRateChange     = "debt.conflicts_with_rate_change"
	CodeDebtNoFixedPayments             = "debt.no_fixed_payments"
	CodeDebtElementCurrency             = "debt.element_currency"

	CodeAuthServerDisabled                    = "authserver.disabled"
	CodeAuthServerClientNotFound              = "authserver.client_not_found"
	CodeAuthServerRedirectMismatch            = "authserver.redirect_uri_mismatch"
	CodeAuthServerGrantNotFound               = "authserver.grant_not_found"
	CodeAuthServerAppNotYours                 = "authserver.app_not_yours"
	CodeAuthServerAppNotFound                 = "authserver.app_not_found"
	CodeAuthServerAppNotApproved              = "authserver.app_not_approved"
	CodeAuthServerAppNotificationsNotApproved = "authserver.app_notifications_not_approved"
	CodeAuthServerAppAINotAllowed             = "authserver.app_ai_not_allowed"
	CodeAuthServerAppAINotApproved            = "authserver.app_ai_not_approved"
	CodeAuthServerAppAIUnavailable            = "authserver.app_ai_unavailable"
	CodeAuthServerAppAIOff                    = "authserver.app_ai_off"
	CodeAuthServerAppAIFailed                 = "authserver.app_ai_failed"
	CodeAuthServerAppNotInstalled             = "authserver.app_not_installed"
	CodeAuthServerAppGlobal                   = "authserver.app_global"
	CodeAuthServerAppInstallDisabled          = "authserver.app_install_disabled"
	CodeAuthServerAppNotForServer             = "authserver.app_not_for_server"
	CodeAuthServerManifestUnavailable         = "authserver.manifest_unavailable"
	CodeAuthServerManifestInvalid             = "authserver.manifest_invalid"
	CodeAuthServerManifestChanged             = "authserver.manifest_changed"
	CodeAuthServerTooManyApps                 = "authserver.too_many_apps"
	CodeAuthServerAppBusy                     = "authserver.app_busy"
	CodeAuthServerAppDataDeletionPending      = "authserver.app_data_deletion_pending"
	CodeAuthServerAppMCPNotReady              = "authserver.app_mcp_not_ready"
	CodeAuditCursorInvalid                    = "audit.cursor_invalid"

	CodeNotificationTelegramUnavailable   = "notification.telegram_unavailable"
	CodeNotificationSessionRequired       = "notification.session_required"
	CodeNotificationPairingNotFound       = "notification.pairing_not_found"
	CodeNotificationPairingCodeInvalid    = "notification.pairing_code_invalid"
	CodeNotificationNotFound              = "notification.not_found"
	CodeNotificationChannelUnsupported    = "notification.channel_unsupported"
	CodeNotificationDeviceSessionRequired = "notification.device_session_required"
	CodeNotificationPushUnavailable       = "notification.push_unavailable"
	CodeNotificationTestNotConnected      = "notification.test_not_connected"
)

var AllCodes = []string{
	CodeIsBlank,
	CodeInvalidChoice,
	CodeInvalidFormat,
	CodeInvalidUUID,
	CodeInvalidEmail,
	CodeTooLong,
	CodeTooShort,
	CodeOutOfRange,
	CodeTooManyAttempts,
	CodeReadonlyAccess,
	CodeInvalidCredentials,

	CodeOperationLocked,
	CodeInvalidDatetimeFormat,
	CodeInvalidDatetime,
	CodeIconRequired,
	CodeFolderNameLength,
	CodeInvalidCurrencyCode,
	CodeInvalidID,

	CodeAccountNameLength,
	CodeAccountListEmpty,
	CodeAccountFolderListEmpty,
	CodeAccountFolderAlreadyExists,
	CodeAccountKindInvalid,
	CodeAccountLimitNotAllowed,
	CodeAccountLimitInvalid,

	CodeBudgetNameLength,
	CodeBudgetEnvelopeNameLength,
	CodeBudgetInvalidElementTypeAlias,
	CodeBudgetInvalidRoleAlias,
	CodeBudgetTransactionFilterRequired,
	CodeBudgetEnvelopeSideMixed,
	CodeBudgetFolderSideMixed,
	CodeBudgetEnvelopeMemberNotCategory,
	CodeBudgetSavingsFolderNotAllowed,
	CodeBudgetElementHasDebt,
	CodeBudgetAccountNotRemovable,
	CodeBudgetSavingsAccountNotMember,
	CodeBudgetSavingsRemovalUnconfirmed,
	CodeBudgetAccountsRequired,
	CodeBudgetArchived,
	CodeBudgetEndBeforeStart,
	CodeBudgetInvalidPeriodStartDay,
	CodeBudgetCommentNotFound,
	CodeBudgetCommentForbidden,
	CodeBudgetIDInUse,

	CodeCategoryNameLength,
	CodeCategoryTypeInvalid,
	CodeCategoryNotFound,
	CodeCategoryCannotBeMerged,
	CodeCategoryListEmpty,

	CodeConnectionInvalidUUID,
	CodeConnectionInvalidRoleAlias,
	CodeConnectionInvalidCode,
	CodeConnectionInvitingYourself,
	CodeConnectionDeletingYourself,
	CodeConnectionInviteNotFound,

	CodePayeeNameLength,
	CodePayeeAlreadyExists,
	CodePayeeCannotBeMerged,
	CodePayeeListEmpty,

	CodeTagNameLength,
	CodeTagAlreadyExists,
	CodeTagCannotBeMerged,
	CodeTagListEmpty,

	CodeLabelNameLength,
	CodeLabelCannotBeMerged,
	CodeLabelListEmpty,

	CodeCurrencyAlreadyExists,
	CodeCurrencyNameLength,
	CodeCurrencySymbolLength,
	CodeCurrencyFractionDigitsRange,
	CodeCurrencyRateInvalid,
	CodeCurrencyNotAvailable,
	CodeCurrencyInUse,
	CodeCurrencyBaseImmutable,
	CodeCurrencyCannotBeHidden,
	CodeCurrencyRateRangeOrder,
	CodeCurrencyRateRangeTooLong,

	CodeTokenNameLength,
	CodeTokenInvalidExpirationDate,
	CodeTokenExpirationInFuture,
	CodeTokenRetentionNegative,

	CodeTransactionAccountNotAvailable,
	CodeTransactionItemNotAvailable,
	CodeTransactionInvalidImportFile,
	CodeTransactionTooManyLabels,
	CodeTransactionAccountDeleted,
	CodeTransactionCategoryTypeMismatch,
	CodeTransactionDayChanged,
	CodeTransactionCannotMove,
	CodeTransactionStatementUnavailable,
	CodeTransactionStatementUnreadable,
	CodeTransactionStatementUnsupported,

	CodeRecurringCompleted,
	CodeRecurringEndsBeforeNextPayment,
	CodeRecurringOccurrenceMoved,

	CodeUserReportPeriodInvalid,
	CodeUserLanguageInvalid,
	CodeUserAlreadyExists,
	CodeUserRegistrationDisabled,
	CodeUserPasswordIncorrect,
	CodeUserResetPasswordError,
	CodeUserResetCodeExpired,
	CodeUserEmailVerificationRequired,
	CodeUserVerificationCodeInvalid,
	CodeUserVerificationCodeExpired,
	CodeUserEmailUnchanged,
	CodeUserPasswordLoginDisabled,
	CodeUserDeletionAlreadyMarked,
	CodeUserDeletionNotMarked,
	CodeOnboardingHandoffPending,

	CodeImportSourceNotFound,
	CodeImportProviderUnsupported,
	CodeImportAccountLinkExists,
	CodeImportCurrencyMismatch,
	CodeImportLinkNotQueued,
	CodeImportLinkNotSkipped,
	CodeImportEventNotFailed,
	CodeImportLinkNotDeleted,
	CodeImportSetupTokenRejected,
	CodeImportBridgeTokenRejected,
	CodeImportProviderUnavailable,
	CodeImportSyncRangeInvalid,
	CodeImportAccessUrlInvalid,
	CodeImportRuleSkipNotApplicable,
	CodeImportBridgeConnectionEnded,
	CodeImportCredentialKeyChanged,
	CodeImportCredentialKeyRequired,
	CodeImportBridgeNeedsUser,
	CodeImportBridgeSignInAgain,
	CodeImportBridgeUnsupported,
	CodeOAuthProviderNotConfigured,
	CodeOAuthHandoffInvalid,
	CodeOAuthLastIdentity,
	CodeOAuthIdentityNotFound,
	CodeOAuthLinkInvalid,
	CodeOAuthIdentityTaken,
	CodeOAuthProviderAlreadyLinked,
	CodeOAuthLastSignInMethod,

	CodeAuthServerDisabled,
	CodeAuthServerClientNotFound,
	CodeAuthServerRedirectMismatch,
	CodeAuthServerGrantNotFound,
	CodeAuthServerAppNotYours,
	CodeAuthServerAppNotFound,
	CodeAuthServerAppNotApproved,
	CodeAuthServerAppNotificationsNotApproved,
	CodeAuthServerAppAINotAllowed,
	CodeAuthServerAppAINotApproved,
	CodeAuthServerAppAIUnavailable,
	CodeAuthServerAppAIOff,
	CodeAuthServerAppAIFailed,
	CodeAuthServerAppNotInstalled,
	CodeAuthServerAppGlobal,
	CodeAuthServerAppInstallDisabled,
	CodeAuthServerAppNotForServer,
	CodeAuthServerManifestUnavailable,
	CodeAuthServerManifestInvalid,
	CodeAuthServerManifestChanged,
	CodeAuthServerTooManyApps,
	CodeAuthServerAppBusy,
	CodeAuthServerAppDataDeletionPending,
	CodeAuthServerAppMCPNotReady,
	CodeAuditCursorInvalid,

	CodeDebtPaymentsDontCover,
	CodeDebtElementNotEligible,
	CodeDebtElementHasDebt,
	CodeDebtStartBeforePreviousEnd,
	CodeDebtCannotReopen,
	CodeDebtPaidOff,
	CodeDebtLastPaymentBeforeStart,
	CodeDebtStartInFuture,
	CodeDebtNotSetUp,
	CodeDebtConflictsWithReconciliation,
	CodeDebtConflictsWithRateChange,
	CodeDebtNoFixedPayments,
	CodeDebtElementCurrency,

	CodeNotificationTelegramUnavailable,
	CodeNotificationSessionRequired,
	CodeNotificationPairingNotFound,
	CodeNotificationPairingCodeInvalid,
	CodeNotificationNotFound,
	CodeNotificationChannelUnsupported,
	CodeNotificationDeviceSessionRequired,
	CodeNotificationPushUnavailable,
	CodeNotificationTestNotConnected,
}
