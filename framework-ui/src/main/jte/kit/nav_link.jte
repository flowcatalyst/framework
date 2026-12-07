@import io.flowcatalyst.framework.ui.kit.*
@import static io.flowcatalyst.framework.ui.kit.Markup.*
@param Props.NavItem it
@param String cls
<a href="${url(it.href())}" class="${cls}" title="${it.label()}" aria-current="${it.current() ? "page" : null}">@template.kit.icon(name = it.icon(), cls = "fc-nav-icon")<span class="fc-nav-label">${it.label()}</span></a>
