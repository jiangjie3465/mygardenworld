package com.silkage.mygardenworld.core.ui

import com.google.protobuf.Timestamp
import com.mygardenworld.v1.Account
import com.mygardenworld.v1.AccountHealth
import com.mygardenworld.v1.AccountStatus
import com.mygardenworld.v1.AccountRedeemAttemptStatus
import com.mygardenworld.v1.AlipayLoginStatus
import com.mygardenworld.v1.FmlLandView
import com.mygardenworld.v1.FmlRaceTask
import com.mygardenworld.v1.RedeemCode
import com.mygardenworld.v1.RedeemValidation
import com.mygardenworld.v1.Channel
import com.mygardenworld.v1.Event
import com.mygardenworld.v1.LandView
import com.mygardenworld.v1.PlanStatus
import com.mygardenworld.v1.PlannedOperation
import com.mygardenworld.v1.WorkspaceLogCategory
import com.silkage.mygardenworld.core.game.Catalog
import java.text.NumberFormat
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

/** Formatting and label helpers ported from web/src/components/dashboard/dashboard-utils.tsx. */
object Format {
    private val numberFormat: NumberFormat = NumberFormat.getIntegerInstance(Locale.CHINA)
    private val timestampFormat = SimpleDateFormat("MM-dd HH:mm:ss", Locale.CHINA)
    private val clockFormat = SimpleDateFormat("HH:mm", Locale.CHINA)
    private val dayClockFormat = SimpleDateFormat("MM-dd HH:mm", Locale.CHINA)

    fun count(value: Number): String = synchronized(numberFormat) { numberFormat.format(value.toLong()) }

    fun timestamp(ts: Timestamp?): String {
        if (ts == null || (ts.seconds == 0L && ts.nanos == 0)) return "-"
        val ms = ts.seconds * 1000 + ts.nanos / 1_000_000
        if (ms <= 0) return "-"
        return synchronized(timestampFormat) { timestampFormat.format(Date(ms)) }
    }

    fun clock(ms: Long): String = if (ms <= 0) "-" else synchronized(clockFormat) { clockFormat.format(Date(ms)) }

    fun dayClock(ms: Long): String = if (ms <= 0) "-" else synchronized(dayClockFormat) { dayClockFormat.format(Date(ms)) }

    fun dayId(dayId: Int): String {
        if (dayId < 20000101 || dayId > 21001231) return if (dayId != 0) dayId.toString() else "-"
        return "%d-%02d-%02d".format(dayId / 10000, (dayId % 10000) / 100, dayId % 100)
    }

    fun remaining(ms: Long): String {
        val seconds = ((ms - System.currentTimeMillis()) / 1000).coerceAtLeast(1)
        if (seconds < 60) return "${seconds}秒"
        val minutes = (seconds + 59) / 60
        if (minutes < 60) return "${minutes}分钟"
        return "${(minutes + 59) / 60}小时"
    }

    private val areaSuffix = Regex("""\s*·?\s*第\s*\d+\s*区(?:\s*#\d+)?\s*$""")
    private val serverPrefix = Regex("""^s\d{2,}[.．·\s_-]+""", RegexOption.IGNORE_CASE)
    private val areaInName = Regex("""第\s*(\d+)\s*区""")
    private val serverInName = Regex("""^s(\d{2,})[.．·\s_-]+""", RegexOption.IGNORE_CASE)

    fun accountNickname(account: Account): String {
        val withoutArea = account.name.replace(areaSuffix, "").trim()
        val withoutServer = withoutArea.replace(serverPrefix, "").trim()
        return withoutServer.ifEmpty { withoutArea.ifEmpty { account.name.ifEmpty { "账号" } } }
    }

    fun accountArea(account: Account, status: AccountStatus?): String {
        val gsIdx = status?.gsIdx?.takeIf { it > 0 } ?: account.gsIdx
        if (gsIdx > 0) return "第${gsIdx}区"
        areaInName.find(account.name)?.let { return "第${it.groupValues[1]}区" }
        serverInName.find(account.name)?.let { return "第${it.groupValues[1]}区" }
        return "未知区"
    }

    fun channel(channel: Channel): String = when (channel) {
        Channel.CHANNEL_IOS -> "iOS"
        Channel.CHANNEL_ALIPAY -> "Alipay"
        else -> "未知渠道"
    }

    fun alipayStatus(status: AlipayLoginStatus): String = when (status) {
        AlipayLoginStatus.ALIPAY_LOGIN_STATUS_WAITING_FOR_SCAN -> "等待 Alipay 扫码确认"
        AlipayLoginStatus.ALIPAY_LOGIN_STATUS_PROCESSING -> "正在验证游戏登录…"
        AlipayLoginStatus.ALIPAY_LOGIN_STATUS_COMPLETE -> "绑定完成"
        AlipayLoginStatus.ALIPAY_LOGIN_STATUS_EXPIRED -> "二维码已过期"
        AlipayLoginStatus.ALIPAY_LOGIN_STATUS_FAILED -> "登录验证失败"
        else -> "准备扫码"
    }

    fun accountConnected(account: Account?, status: AccountStatus?): Boolean = status?.connected ?: (account?.connected ?: false)

    /** Durable deletion intent; the account stays listed until cleanup completes. */
    fun accountDeleting(account: Account?, status: AccountStatus?): Boolean = account?.deletionPending == true || status?.deletionPending == true

    fun duration(seconds: Long): String = when {
        seconds <= 0 -> "-"
        seconds < 60 -> "${seconds}秒"
        seconds < 3600 -> "${seconds / 60}分" + if (seconds % 60 > 0) "${seconds % 60}秒" else ""
        else -> "${seconds / 3600}小时" + if (seconds % 3600 >= 60) "${seconds % 3600 / 60}分" else ""
    }

    private val deletionPhases = mapOf(
        "queued" to "等待后台清理", "wait_lifecycle" to "等待账号操作结束", "stop_runner" to "停止账号连接",
        "drain_game_work" to "等待游戏请求结束", "wait_writer" to "等待数据库写连接", "begin_transaction" to "等待数据库写锁",
        "event_log" to "清理运行日志", "operation_log" to "清理操作日志", "redeem_attempts" to "清理兑换记录",
        "notification_outbox" to "清理通知记录", "notification_incidents" to "清理通知状态", "commit" to "提交本批清理", "finalize" to "移除账号记录",
    )

    private val deletionErrors = mapOf(
        "busy" to "数据库正被其他操作占用", "timeout" to "本阶段处理超时", "cancelled" to "本次清理被中断",
        "disk_full" to "磁盘空间不足，请先释放空间", "io" to "磁盘读写失败，请检查存储状态",
        "permission" to "数据库写入权限不足，请检查文件和目录权限", "corrupt" to "数据库异常，请停止服务并检查备份",
        "database" to "数据库清理失败，请查看服务进程日志中的 account deletion deferred",
    )

    fun deletionPhase(phase: String): String = deletionPhases[phase] ?: "后台处理中"

    fun deletionError(kind: String): String = deletionErrors[kind] ?: deletionErrors.getValue("database")

    fun statusIssues(status: AccountStatus?): List<String> {
        if (status == null) return emptyList()
        val d = status.diagnostics
        val issues = LinkedHashSet<String>()
        if (d.sessionInvalidatedReason.isNotBlank()) issues += d.sessionInvalidatedReason.trim()
        if (d.requestsPaused) d.blockedReasonsList.forEach { if (it.isNotBlank()) issues += it.trim() }
        listOf(status.lastError, d.lastOperationError).forEach { if (it.isNotBlank()) issues += it.trim() }
        d.blockedReasonsList.forEach { if (it.isNotBlank()) issues += it.trim() }
        if (d.requestsPaused && issues.isEmpty()) issues += "账号游戏请求已暂停。"
        if (status.health == AccountHealth.ACCOUNT_HEALTH_BLOCKED && issues.isEmpty()) issues += "账号处于异常状态，但后端未返回具体原因。"
        return issues.toList()
    }

    fun accountAbnormal(status: AccountStatus?): Boolean {
        if (status == null) return false
        if (statusIssues(status).isNotEmpty()) return true
        return status.health == AccountHealth.ACCOUNT_HEALTH_BLOCKED ||
            status.health == AccountHealth.ACCOUNT_HEALTH_SESSION_EXPIRED ||
            status.lastError.isNotBlank()
    }

    /** Returns label and tone for the health badge. */
    fun healthBadge(account: Account?, status: AccountStatus?): Pair<String, BadgeTone> = when {
        accountDeleting(account, status) -> (if (status?.deletionFailed ?: account?.deletionFailed == true) "清理待重试" else "删除中") to BadgeTone.NEUTRAL
        accountAbnormal(status) -> "异常" to BadgeTone.DANGER
        !accountConnected(account, status) -> "离线" to BadgeTone.NEUTRAL
        else -> "在线" to BadgeTone.SUCCESS
    }

    fun planStatus(status: PlanStatus): String = when (status) {
        PlanStatus.PLAN_STATUS_READY -> "可执行"
        PlanStatus.PLAN_STATUS_MANAGED -> "调度"
        PlanStatus.PLAN_STATUS_SYNC_ONLY -> "同步"
        PlanStatus.PLAN_STATUS_ADAPTER_MISSING -> "缺适配"
        PlanStatus.PLAN_STATUS_BLOCKED -> "阻塞"
        PlanStatus.PLAN_STATUS_SKIPPED -> "跳过"
        else -> "等待"
    }

    fun operationCooling(op: PlannedOperation): Boolean = op.cooldownUntilMs > System.currentTimeMillis()

    fun operationBadge(op: PlannedOperation): Pair<String, BadgeTone> = when {
        operationCooling(op) -> "冷却" to BadgeTone.SECONDARY
        op.status == PlanStatus.PLAN_STATUS_BLOCKED || op.blockedReasonsCount > 0 -> "阻塞" to BadgeTone.DANGER
        op.syncOnly -> "同步" to BadgeTone.NEUTRAL
        !op.executable -> planStatus(op.status) to BadgeTone.NEUTRAL
        op.status == PlanStatus.PLAN_STATUS_MANAGED -> "调度" to BadgeTone.SECONDARY
        else -> "可执行" to BadgeTone.PRIMARY
    }

    fun operationTitle(op: PlannedOperation): String =
        op.label.ifBlank { actionLabel(op.action).ifBlank { op.domain.ifBlank { op.rpc.ifBlank { "操作" } } } }

    fun operationTarget(op: PlannedOperation, catalog: Catalog): String {
        val landIds = operationLandIds(op)
        if (landIds.isNotEmpty()) return landIds.joinToString("、") { landDisplayName(it) }
        if (op.rpc == "flowerArt.makeFlowerArt") {
            val art = if (op.itemId != 0) catalog.itemName(op.itemId) else "花艺"
            val count = if (op.count != 0) "x${op.count}" else ""
            val prefix = if (op.domain == "order.customer" && op.targetId != 0) "NPC ${op.targetId}" else ""
            return listOf(prefix, art, count).filter { it.isNotBlank() }.joinToString(" ")
        }
        if (op.rpc == "orderCustomer.finishOrder" || op.rpc == "orderCustomer.rejectOrder") return if (op.targetId != 0) "NPC ${op.targetId}" else ""
        if (op.targetUid != 0L) return "UID ${op.targetUid}" + if (op.targetId != 0) " · 槽位 ${op.targetId}" else ""
        if (op.targetUidsCount > 0) return "${op.targetUidsCount} 个候选 UID"
        return listOf(
            if (op.targetId != 0) targetIdLabel(op) else "",
            if (op.itemId != 0) catalog.itemName(op.itemId) else "",
            if (op.flowerId != 0) catalog.itemName(op.flowerId) else "",
            if (op.count != 0) "x${op.count}" else "",
        ).filter { it.isNotBlank() }.joinToString(" ")
    }

    fun operationCost(op: PlannedOperation, catalog: Catalog): String {
        if (op.costGatesCount > 0) {
            val gates = op.costGatesList.filter { it.required > 0 }.map { gate ->
                val label = gate.label.ifBlank { if (gate.itemId != 0) catalog.itemName(gate.itemId) else "成本" }
                val availability = if (gate.available > 0 || gate.status == PlanStatus.PLAN_STATUS_BLOCKED) "/${gate.available}" else ""
                "$label ${gate.required}$availability"
            }
            if (gates.isNotEmpty()) return "成本 ${gates.joinToString("、")}"
        }
        val costs = buildList {
            if (op.goldCost != 0) add("金币 ${op.goldCost}")
            if (op.diamondCost != 0) add("元宝 ${op.diamondCost}")
            op.itemCostMap.filter { it.value > 0 }.forEach { (id, count) -> add("${catalog.itemName(id)}x$count") }
        }
        return if (costs.isEmpty()) "" else "成本 ${costs.joinToString("、")}"
    }

    fun operationNote(op: PlannedOperation): String {
        if (operationCooling(op)) return "${op.cooldownReason.ifBlank { "操作冷却中" }}，${remaining(op.cooldownUntilMs)}后重试"
        val raw = if (op.blockedReasonsCount > 0) op.blockedReasonsList.joinToString("、") else op.reason
        return reasonLabel(raw)
    }

    private fun operationLandIds(op: PlannedOperation): List<Int> {
        if (op.landIdsCount > 0) return op.landIdsList
        if ((op.domain.startsWith("farm.") || op.rpc.startsWith("usrLand.")) && op.targetId > 0) return listOf(op.targetId)
        return emptyList()
    }

    private fun targetIdLabel(op: PlannedOperation): String = when {
        op.domain == "order.customer" -> "NPC ${op.targetId}"
        op.domain.startsWith("order.flower_art") -> "花架 ${op.targetId}"
        op.domain.startsWith("union.") -> "目标 ${op.targetId}"
        else -> "#${op.targetId}"
    }

    fun actionLabel(action: String): String = when (action) {
        "harvest" -> "收获"
        "plant" -> "种植"
        "water" -> "浇水"
        "finish", "submit" -> "提交"
        "reject" -> "暂时无货"
        "claim", "recv" -> "领取"
        "craft" -> "制作"
        "sell" -> "上架"
        "sync" -> "同步"
        "buy" -> "购买"
        "unlock" -> "解锁"
        "cultivate" -> "培育"
        "feed" -> "喂食"
        "stroke" -> "互动"
        "find_pet" -> "寻回"
        "handle_event" -> "处理"
        else -> action
    }

    fun reasonLabel(reason: String): String = when {
        reason.isBlank() -> ""
        reason == "ready land" || reason.contains("initial bloom ready") || reason.contains("elapsed") -> "可收获"
        reason == "land is empty" -> "空地"
        reason.contains("awaiting first water") -> "待浇水"
        reason.contains("regrowing") -> "成长中"
        reason.contains("not actionable") -> "等待"
        reason.contains("no observed") -> "未同步"
        else -> reason
    }

    fun recommendation(value: String): String = when (value) {
        "harvest" -> "可采收"
        "plant" -> "可种植"
        "water" -> "可浇水"
        "wait" -> "等待"
        "unlock" -> "待开"
        "locked" -> "锁定"
        "unknown", "" -> "未知"
        else -> value
    }

    fun landStatus(status: String): String = when (status) {
        "opened" -> "已开"
        "unopened" -> "未开"
        "locked" -> "锁定"
        "" -> "未知"
        else -> status
    }

    fun landDisplayNumber(landId: Int): Int = if (landId in 1001..1999) landId - 1000 else landId

    fun landDisplayName(landId: Int): String = "#${landDisplayNumber(landId)}"

    fun landTiming(land: LandView, status: String): String {
        when (land.recommendation) {
            "harvest" -> return "可收获"
            "water" -> return "待浇水"
            "plant" -> return "待种植"
        }
        if (status != "opened") return landStatus(status)
        val next = clock(land.nextTimeMs)
        if (next != "-") return "成熟 $next"
        return if (land.flowerId > 0) "成长中" else "待同步"
    }

    fun categoryLabel(category: String): String = when (category) {
        "basic" -> "基础"
        "water" -> "水滴"
        "plant" -> "种植"
        "order" -> "订单"
        "union" -> "公会"
        "race" -> "竞赛"
        "activity" -> "活动"
        "account" -> "账号"
        "system" -> "系统"
        "" -> "-"
        else -> category
    }

    fun remainingMinutes(ms: Long): String {
        val totalMinutes = ((ms + 59_999) / 60_000).coerceAtLeast(1)
        val days = totalMinutes / (24 * 60)
        val hours = (totalMinutes % (24 * 60)) / 60
        val minutes = totalMinutes % 60
        return when {
            days > 0 -> "${days}天" + if (hours > 0) "${hours}小时" else ""
            hours > 0 -> "${hours}小时" + if (minutes > 0) "${minutes}分" else ""
            else -> "${minutes}分钟"
        }
    }

    fun activityPhase(phase: Int): String = when (phase) {
        1 -> "预告期"
        2 -> "进行中"
        3 -> "领奖期"
        4 -> "已结束"
        else -> "未开始"
    }

    fun activityPhaseDetail(phase: Int, phaseEndMs: Long, endMs: Long): String {
        if (phase == 4) return if (endMs > 0) "结束于 ${clock(endMs)}" else "活动已结束"
        if (phaseEndMs <= 0) return "阶段时间尚未同步"
        val remaining = phaseEndMs - System.currentTimeMillis()
        if (remaining <= 0) return "等待服务端阶段更新"
        val prefix = when (phase) { 1 -> "距开始"; 3 -> "领奖剩余"; else -> "剩余" }
        return "$prefix ${remainingMinutes(remaining)}"
    }

    fun fmlLandTiming(land: FmlLandView): String {
        when (land.recommendation) {
            "harvest" -> return if (land.pendingHarvest > 0) "可收获 ${land.pendingHarvest} 朵" else "可收获"
            "plant" -> return "待种植"
        }
        val next = clock(land.nextMatureMs)
        if (next != "-") return "下朵 $next"
        if (land.flowerId > 0 && land.stockCap > 0 && land.pendingHarvest >= land.stockCap) return "库存已满"
        return if (land.flowerId > 0) "成长中" else "空地"
    }

    fun raceTaskReady(task: FmlRaceTask, nowMs: Long): Boolean {
        val reason = task.takeSkipReason.trim()
        if (reason.isEmpty()) return true
        return reason.startsWith("冷却中") && task.appearTimeMs <= nowMs
    }

    fun raceTaskAvailability(task: FmlRaceTask, nowMs: Long): String {
        val reason = task.takeSkipReason.trim()
        if (raceTaskReady(task, nowMs)) return "现在可抢"
        if (reason.startsWith("冷却中")) {
            val remain = ((task.appearTimeMs - nowMs + 999) / 1000).coerceAtLeast(1)
            if (remain < 60) return "$remain 秒后可抢"
            val minutes = remain / 60
            val seconds = remain % 60
            return "$minutes 分" + (if (seconds > 0) " $seconds 秒" else "") + "后可抢"
        }
        return if (reason.isNotEmpty()) "不可抢：$reason" else "状态待刷新"
    }

    fun raceTaskProgress(task: FmlRaceTask): String? = when {
        task.targetCnt > 0 -> "进度 ${task.finishCnt}/${task.targetCnt}"
        task.finishCnt > 0 -> "已有进度 ${task.finishCnt}"
        else -> null
    }

    fun redeemAttemptStatus(status: AccountRedeemAttemptStatus): Pair<String, BadgeTone> = when (status) {
        AccountRedeemAttemptStatus.ACCOUNT_REDEEM_ATTEMPT_STATUS_SUCCESS -> "兑换成功" to BadgeTone.PRIMARY
        AccountRedeemAttemptStatus.ACCOUNT_REDEEM_ATTEMPT_STATUS_ALREADY_REDEEMED -> "此前已兑换" to BadgeTone.SECONDARY
        AccountRedeemAttemptStatus.ACCOUNT_REDEEM_ATTEMPT_STATUS_EXPIRED -> "已过期" to BadgeTone.NEUTRAL
        AccountRedeemAttemptStatus.ACCOUNT_REDEEM_ATTEMPT_STATUS_INVALID -> "无效码" to BadgeTone.DANGER
        AccountRedeemAttemptStatus.ACCOUNT_REDEEM_ATTEMPT_STATUS_RUNNING -> "兑换中" to BadgeTone.SECONDARY
        AccountRedeemAttemptStatus.ACCOUNT_REDEEM_ATTEMPT_STATUS_RETRYABLE -> "等待重试" to BadgeTone.NEUTRAL
        AccountRedeemAttemptStatus.ACCOUNT_REDEEM_ATTEMPT_STATUS_UNKNOWN -> "结果未知" to BadgeTone.NEUTRAL
        else -> "等待处理" to BadgeTone.NEUTRAL
    }

    fun redeemExpired(code: RedeemCode): Boolean =
        code.validation == RedeemValidation.REDEEM_VALIDATION_EXPIRED ||
            (code.hasExpiresAt() && code.expiresAt.seconds * 1000 <= System.currentTimeMillis())

    fun redeemValidation(code: RedeemCode): Pair<String, BadgeTone> {
        val expired = redeemExpired(code)
        if (expired) return "已过期" to BadgeTone.DANGER
        return when (code.validation) {
            RedeemValidation.REDEEM_VALIDATION_SUCCESS -> "本节点已验证" to BadgeTone.SECONDARY
            RedeemValidation.REDEEM_VALIDATION_ALREADY_REDEEMED -> "已被兑换" to BadgeTone.SECONDARY
            RedeemValidation.REDEEM_VALIDATION_INVALID -> "错误码" to BadgeTone.DANGER
            RedeemValidation.REDEEM_VALIDATION_RETRYABLE -> "等待重试" to BadgeTone.NEUTRAL
            RedeemValidation.REDEEM_VALIDATION_UNKNOWN -> "等待确认" to BadgeTone.NEUTRAL
            else -> (if (code.hasCommunityVerifiedAt()) "社区已验证" else "待验证") to BadgeTone.NEUTRAL
        }
    }

    fun redeemExpiry(code: RedeemCode): String {
        if (redeemExpired(code)) return if (code.validation == RedeemValidation.REDEEM_VALIDATION_EXPIRED) "游戏已判定过期" else "已过期"
        if (code.permanent) return "未知期限"
        if (!code.hasExpiresAt()) return "待确认"
        val ms = code.expiresAt.seconds * 1000 - System.currentTimeMillis()
        if (ms <= 0) return "已过期"
        val minutes = (ms + 59_999) / 60_000
        if (minutes < 60) return "${minutes}分钟后过期"
        val hours = (minutes + 59) / 60
        if (hours < 48) return "${hours}小时后过期"
        return "${(hours + 23) / 24}天后过期"
    }

    fun eventTitle(event: Event): String {
        if (event.label.isNotBlank()) return event.label
        return when {
            event.kind == "order_satin_finish" -> "绸缎订单"
            event.kind == "order_decorate_finish" -> "建材订单"
            event.kind == "waterwheel" -> "水车水滴"
            event.kind == "free_water" -> "限时水滴"
            event.domain.contains("resident.satin") -> "绸缎订单"
            event.domain.contains("resident.decorate") -> "建材订单"
            else -> listOf(event.domain, event.action).filter { it.isNotBlank() }.joinToString(".").ifBlank { event.kind.ifBlank { "-" } }
        }
    }

    fun eventMessage(event: Event): String = event.message.ifBlank { event.payloadJson }

    fun logCategory(category: WorkspaceLogCategory): String = when (category) {
        WorkspaceLogCategory.WORKSPACE_LOG_CATEGORY_ACCOUNT -> "账号"
        WorkspaceLogCategory.WORKSPACE_LOG_CATEGORY_BASIC -> "基础"
        WorkspaceLogCategory.WORKSPACE_LOG_CATEGORY_GARDEN -> "花园"
        WorkspaceLogCategory.WORKSPACE_LOG_CATEGORY_ORDERS -> "订单"
        WorkspaceLogCategory.WORKSPACE_LOG_CATEGORY_UNION -> "公会"
        WorkspaceLogCategory.WORKSPACE_LOG_CATEGORY_ACTIVITIES -> "活动"
        WorkspaceLogCategory.WORKSPACE_LOG_CATEGORY_WAREHOUSE -> "仓库"
        else -> "系统"
    }
}
