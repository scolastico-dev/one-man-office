package dev.scolastico.omo.notifications

import android.content.ComponentName
import android.content.Intent
import android.os.Binder
import android.os.Bundle
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.Message
import android.os.Messenger
import androidx.activity.ComponentActivity
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk=[35])
class ProxyBrowserOwnerTest {
    @Test fun owner_process_death_stops_the_browser_and_releases_its_binding_once() {
        val owner=Robolectric.buildActivity(ComponentActivity::class.java).setup()
        val activity=owner.get()
        var stopped=0
        val connection=ProxyBrowserOwnerConnection(activity,"generation",{}, {stopped++})
        connection.start()
        connection.onServiceDisconnected(ComponentName(activity,ProxyBrowserOwnerService::class.java))
        connection.onServiceDisconnected(ComponentName(activity,ProxyBrowserOwnerService::class.java))
        assertEquals(1,stopped)
        assertTrue(shadowOf(activity.application).unboundServiceConnections.contains(connection))
        connection.close();owner.destroy()
    }
    @Test fun browser_binder_death_retires_the_native_listener_without_activity_on_destroy() {
        val service=Robolectric.buildService(ProxyBrowserOwnerService::class.java).create()
        var retired=0
        ProxyBrowserOwners.watch("generation") {retired++}
        var death:IBinder.DeathRecipient?=null
        val browser=object:Binder() {
            override fun linkToDeath(recipient:IBinder.DeathRecipient,flags:Int) {death=recipient}
            override fun unlinkToDeath(recipient:IBinder.DeathRecipient,flags:Int)=true
        }
        val message=Message.obtain().apply {
            what=1
            data=Bundle().apply {putString("id","generation")}
            replyTo=Messenger(browser)
        }
        Messenger(service.get().onBind(Intent())).send(message)
        shadowOf(Looper.getMainLooper()).idle()
        assertNotNull(death)
        death!!.binderDied()
        shadowOf(Looper.getMainLooper()).idle()
        assertEquals(1,retired)
        death!!.binderDied()
        shadowOf(Looper.getMainLooper()).idle()
        assertEquals(1,retired)
        service.destroy()
    }
    @Test fun owner_and_browser_run_in_separate_private_processes() {
        val app=org.robolectric.RuntimeEnvironment.getApplication()
        val manager=app.packageManager
        val browser=manager.getActivityInfo(ComponentName(app,ProxyBrowserActivity::class.java),0)
        val owner=manager.getServiceInfo(ComponentName(app,ProxyBrowserOwnerService::class.java),0)
        assertFalse(browser.exported);assertFalse(owner.exported)
        assertTrue(browser.processName.endsWith(":proxy_browser"))
        assertNotEquals(browser.processName,owner.processName)
    }
    @Test fun expected_close_cancels_old_generations_before_a_late_death_callback() {
        var old=0;var current=0
        ProxyBrowserOwners.watch("old") {old++}
        ProxyBrowserOwners.cancel("old")
        ProxyBrowserOwners.watch("current") {current++}
        ProxyBrowserOwners.retire("old")
        assertEquals(0,old);assertEquals(0,current)
        ProxyBrowserOwners.retire("current")
        assertEquals(1,current)
    }
}
