package dev.scolastico.omo.notifications

import org.junit.Assert.*
import org.junit.Test
import android.app.Activity
import android.view.View
import android.webkit.WebView
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.Shadows.shadowOf
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk=[35])
class BrowserPageHistoryTest {
    @Test fun back_and_forward_restore_unflagged_debug_and_flagged_external_contexts() {
        val history=BrowserPageHistory()
        val board="https://board.example/"
        val debug="https://board.example/proxy/debug/"
        val external="https://docs.example/start"
        assertFalse(history.visited(listOf(board),0,true))
        history.opening(false)
        assertFalse(history.visited(listOf(board,debug),1,false))
        history.opening(true)
        assertTrue(history.visited(listOf(board,debug,external),2,false))
        assertFalse(history.visited(listOf(board,debug,external),1,false))
        assertTrue(history.visited(listOf(board,debug,external),2,false))
    }

    @Test fun board_notifications_do_not_erase_a_flagged_forward_history_entry() {
        val history=BrowserPageHistory()
        val editor="https://board.example/proxy/editor/"
        val board="https://board.example/42"
        history.opening(true)
        assertTrue(history.visited(listOf(editor),0,false))
        history.opening(false)
        assertFalse(history.visited(listOf(editor,board),1,true))
        assertTrue(history.visited(listOf(editor,board),0,false))
        assertTrue(history.current(0))
    }

    @Test fun repeated_addresses_keep_distinct_flags_and_new_branches_replace_old_forward_contexts() {
        val history=BrowserPageHistory()
        val url="https://docs.example/"
        history.opening(false)
        assertFalse(history.visited(listOf(url),0,false))
        history.opening(true)
        assertTrue(history.visited(listOf(url,url),1,false))
        assertFalse(history.visited(listOf(url,url),0,false))
        history.opening(false)
        assertFalse(history.visited(listOf(url,url),1,false))
        assertFalse(history.visited(listOf(url,url),0,false))
        assertFalse(history.visited(listOf(url,url),1,false))
    }

    @Test fun redirects_and_app_navigation_keep_the_open_context_until_a_new_explicit_open() {
        val history=BrowserPageHistory()
        history.opening(true)
        assertTrue(history.visited(listOf("https://board.example/_omo/proxy/bootstrap"),0,false))
        assertTrue(history.visited(listOf("https://editor.example/start"),0,false))
        assertTrue(history.visited(listOf("https://editor.example/start","https://editor.example/file"),1,false))
        history.opening(false)
        assertFalse(history.visited(listOf("https://editor.example/start","https://editor.example/file","https://debug.example/"),2,false))
        assertTrue(history.visited(listOf("https://editor.example/start","https://editor.example/file","https://debug.example/"),1,false))
    }
    @Test fun native_history_callbacks_restore_the_actual_toolbar_in_both_directions() {
        val activity=Robolectric.buildActivity(Activity::class.java).setup().get()
        val setup=WebView(activity);activity.setContentView(setup)
        val chrome=TrustedChrome(activity,setup)
        val view=WebView(activity);chrome.showBoard(view)
        val controls=(0 until chrome.frame.childCount).map {chrome.frame.getChildAt(it)}.filterIsInstance<BrowserControls>().single()
        val history=BrowserPageHistory()
        val origin="https://board.example"
        val debug="$origin/proxy/debug/"
        val external="https://docs.example/start"
        history.opening(false)
        shadowOf(view).pushEntryToHistory(debug)
        history.update(view,debug,origin,chrome,true) {}
        assertEquals(View.VISIBLE,controls.visibility)
        history.opening(true)
        shadowOf(view).pushEntryToHistory(external)
        history.update(view,external,origin,chrome,true) {}
        assertEquals(View.GONE,controls.visibility)
        view.goBack()
        history.update(view,debug,origin,chrome,true) {}
        assertEquals(View.VISIBLE,controls.visibility)
        view.goForward()
        history.update(view,external,origin,chrome,true) {}
        assertEquals(View.GONE,controls.visibility)
    }

    @Test fun returning_from_a_board_notification_keeps_the_editor_toolbar_hidden() {
        val activity=Robolectric.buildActivity(Activity::class.java).setup().get()
        val setup=WebView(activity);activity.setContentView(setup)
        val chrome=TrustedChrome(activity,setup)
        val view=WebView(activity);chrome.showBoard(view)
        val controls=(0 until chrome.frame.childCount).map {chrome.frame.getChildAt(it)}.filterIsInstance<BrowserControls>().single()
        val history=BrowserPageHistory()
        val origin="https://board.example"
        val editor="$origin/proxy/editor/"
        val board="$origin/42"
        history.opening(true)
        shadowOf(view).pushEntryToHistory(editor)
        history.update(view,editor,origin,chrome,true) {}
        assertEquals(View.GONE,controls.visibility)
        history.opening(false)
        shadowOf(view).pushEntryToHistory(board)
        history.update(view,board,origin,chrome,true) {}
        assertEquals(View.GONE,controls.visibility)
        view.goBack()
        history.update(view,editor,origin,chrome,true) {}
        history.update(view,editor,origin,chrome,false) {}
        assertEquals(View.GONE,controls.visibility)
    }

}
