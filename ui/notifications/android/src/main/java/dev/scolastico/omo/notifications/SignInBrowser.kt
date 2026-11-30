package dev.scolastico.omo.notifications

import android.app.Activity
import android.content.Intent
import android.net.Uri

/** Opens the native relay handoff in the system browser, separate from board WebViews. */
object SignInBrowser {
    fun open(activity:Activity,url:String) {
        val target=LinkPolicy.outsideTarget(url) ?: throw IllegalArgumentException("Invalid sign-in address.")
        activity.startActivity(Intent(Intent.ACTION_VIEW,Uri.parse(target)).addCategory(Intent.CATEGORY_BROWSABLE))
    }
}
