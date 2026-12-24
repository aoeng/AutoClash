package dev.autoclash.autoclash

import mobile.Mobile
import mobile.Protector

internal fun mobileEngine(): MobileEngine? = object : MobileEngine {
    override fun start(fd: Int, home: String, command: String, protect: (Int) -> Boolean): String {
        val protector = Protector { socket ->
            socket in 0L..Int.MAX_VALUE.toLong() && protect(socket.toInt())
        }
        return Mobile.start(fd.toLong(), home, command, protector)
    }

    override fun command(command: String): String = Mobile.command(command)
    override fun status(): String = Mobile.status()
    override fun stop() = Mobile.stop()
}
