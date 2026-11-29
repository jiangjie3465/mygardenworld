package com.silkage.mygardenworld.feature.workspace

import com.mygardenworld.v1.AccountStatus
import com.mygardenworld.v1.RunnerDiagnostics
import com.silkage.mygardenworld.core.ui.Format
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AccountBannersTest {
    @Test
    fun `unpaused diagnostics do not display recovery guidance`() {
        assertNull(restrictionHint(null))
        assertNull(restrictionHint(RunnerDiagnostics.getDefaultInstance()))
    }

    @Test
    fun `paused requests with a deadline display verification and manual start`() {
        val diagnostics = RunnerDiagnostics.newBuilder()
            .setRequestsPaused(true)
            .setRequestRetryAtMs(1791400000000L)
            .addBlockedReasons("账号等待核验")
            .build()
        val status = AccountStatus.newBuilder().setDiagnostics(diagnostics).setLastError("历史错误").build()

        assertEquals(listOf("账号等待核验", "历史错误"), Format.statusIssues(status))
        assertTrue(restrictionHint(diagnostics)!!.contains("尝试核验"))
        assertTrue(restrictionHint(diagnostics)!!.contains("手动启动账号"))
    }

    @Test
    fun `paused requests without a deadline display recovery settings`() {
        val diagnostics = RunnerDiagnostics.newBuilder().setRequestsPaused(true).build()
        val status = AccountStatus.newBuilder().setDiagnostics(diagnostics).build()

        assertEquals(listOf("账号游戏请求已暂停。"), Format.statusIssues(status))
        assertTrue(restrictionHint(diagnostics)!!.contains("异常后重新认证"))
    }
}
