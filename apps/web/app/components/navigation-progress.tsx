import * as React from "react"
import { useNavigation } from "react-router"

import { Progress } from "~/components/ui/progress"
import { cn } from "~/lib/utils"

export function NavigationProgress() {
  const navigation = useNavigation()
  const isNavigating = navigation.state !== "idle"
  const [value, setValue] = React.useState(0)
  const [visible, setVisible] = React.useState(false)

  React.useEffect(() => {
    if (isNavigating) {
      setVisible(true)
      setValue(15)
      const interval = setInterval(() => {
        setValue((v) => Math.min(v + Math.random() * 10, 90))
      }, 200)
      return () => clearInterval(interval)
    }

    if (!visible) return
    setValue(100)
    const timeout = setTimeout(() => {
      setVisible(false)
      setValue(0)
    }, 400)
    return () => clearTimeout(timeout)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [isNavigating])

  if (!visible) return null

  return (
    <Progress
      value={value}
      className={cn(
        "fixed inset-x-0 top-0 z-[60] h-0.5 rounded-none bg-transparent [&>[data-slot=progress-indicator]]:bg-brand-gradient",
        value >= 100 && "opacity-0 transition-opacity duration-300"
      )}
    />
  )
}
