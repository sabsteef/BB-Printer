package admin

// dutch translates the fixed texts of the page; a text without a translation stays English.
var dutch = map[string]string{
	"Language": "Taal",
	"Printer":  "Printer", "Fingerprint": "Vingerafdruk", "Cancel": "Annuleren", "Check": "Controleer", "Serial": "Serienummer",
	"IP address": "IP-adres", "Serial number": "Serienummer", "Access code": "Toegangscode", "Connected to": "Verbonden met",
	"Change the printer": "Printer wijzigen", "Set up the printer": "Printer instellen", "Trust and save": "Vertrouw en bewaar",
	"The printer at this address shows this certificate:": "De printer op dit adres toont dit certificaat:",
	"This is another certificate than the one stored for this address. Only continue if you know why, for example after a factory reset of the printer.": "Dit is een ander certificaat dan het opgeslagen certificaat voor dit adres. Ga alleen door als je weet waarom, bijvoorbeeld na een fabrieksreset van de printer.",
	"Compare it with the certificate in Bambu Studio or on another trusted device if you can. From now on the bridge accepts only this certificate.":     "Vergelijk het als het kan met het certificaat in Bambu Studio of op een ander vertrouwd toestel. Vanaf nu accepteert de bridge alleen dit certificaat.",
	"No printer yet. Find the details on the printer's own screen: Settings, LAN only mode.":                                                             "Nog geen printer. De gegevens staan op het scherm van de printer zelf: Instellingen, LAN-modus.",
	"First only the certificate of the printer is read. The access code is sent after you confirmed it.":                                                 "Eerst wordt alleen het certificaat van de printer gelezen. De toegangscode gaat pas mee nadat je het hebt bevestigd.",
	"The printer cannot be set up here.": "De printer kan hier niet worden ingesteld.",
	"Check the printer details: a LAN address, a serial of 8 to 32 letters or digits and an access code of 8 letters or digits.": "Controleer de printergegevens: een adres op het thuisnetwerk, een serienummer van 8 tot 32 letters of cijfers en een toegangscode van 8 letters of cijfers.",
	"This check has expired. Check the printer again.":                                                                           "Deze controle is verlopen. Controleer de printer opnieuw.",
	"The printer rejected the access code.":                                                                                      "De printer weigert de toegangscode.",
	"The printer shows another certificate than the one you confirmed. Check the printer again.":                                 "De printer toont een ander certificaat dan je bevestigde. Controleer de printer opnieuw.",
	"This name points outside the home network.":                                                                                 "Deze naam wijst naar buiten het thuisnetwerk.",
	"The printer does not answer. Check the address and that LAN mode is on.":                                                    "De printer antwoordt niet. Controleer het adres en of de LAN-modus aan staat.",
	"The printer was saved. The bridge connects to it now.":                                                                      "De printer is bewaard. De bridge maakt nu verbinding.",
	"bridge": "bridge", "Sign out": "Uitloggen", "Set up": "Instellen", "Sign in": "Inloggen", "Save": "Bewaar", "Add": "Toevoegen", "Copy": "Kopieer", "Copied": "Gekopieerd", "Name": "Naam", "Revoke": "Intrekken",
	"Choose the password of this page.": "Kies het wachtwoord van deze pagina.",
	"Password (at least 12 characters)": "Wachtwoord (minstens 12 tekens)", "Password again": "Wachtwoord nogmaals",
	"Admin password": "Beheerwachtwoord", "New password": "Nieuw wachtwoord", "Change password": "Wachtwoord wijzigen",
	"Changes are waiting for a restart.": "Wijzigingen wachten op een herstart.", "Restart the bridge": "Herstart de bridge",
	"A print is running. Wait until it is finished.": "Er loopt een print. Wacht tot die klaar is.",
	"Pair a device": "Toestel koppelen", "Pairing code": "Koppelcode", "Show the pairing code": "Toon de koppelcode",
	"Treat this code like a password. Anyone who has it can see the printer, camera, files and history.": "Behandel deze code als een wachtwoord. Wie hem heeft, kan de printer, camera, bestanden en geschiedenis zien.",
	"Paste the code in the app on the new device, then sign in with an account to control the printer.":  "Plak de code in de app op het nieuwe toestel en log daarna in met een account om de printer te besturen.",
	"Address and Cloudflare":            "Adres en Cloudflare",
	"Address of the bridge for the app": "Adres van de bridge voor de app",
	"A Cloudflare service token is stored. Leave the fields empty to keep it.": "Er is een Cloudflare-servicetoken opgeslagen. Laat de velden leeg om het te houden.",
	"Only needed when the address is behind Cloudflare Access.":                "Alleen nodig als het adres achter Cloudflare Access zit.",
	"Client ID": "Client-ID", "Client secret": "Client-geheim", "Remove the stored service token": "Verwijder het opgeslagen servicetoken",
	"Accounts": "Accounts", "An account signs in on the app to control the printer.": "Met een account log je in de app in om de printer te besturen.",
	"Sign out the devices of this account": "Log de toestellen van dit account uit", "No accounts yet.": "Nog geen accounts.", "Add an account": "Account toevoegen",
	"Devices": "Toestellen", "last seen": "laatst gezien", "No devices have signed in.": "Er is nog geen toestel ingelogd.",
	"Functions": "Functies", "Start prints": "Prints starten", "The app may start a print after a check and a confirmation.": "De app mag een print starten na een controle en een bevestiging.",
	"Slice on this server": "Slicen op deze server", "Needs the slicer container and the job directory, see the README.": "Vraagt de slicer-container en de opdrachtmap, zie de README.",
	"Calibration": "Kalibratie", "Not tested on a real printer. Moves the toolhead and the bed.": "Niet getest op een echte printer. Beweegt de printkop en het bed.",
	"Security": "Beveiliging", "Change the admin password": "Beheerwachtwoord wijzigen", "Replace the bridge token": "Bridge-token vervangen", "Replace and restart": "Vervang en herstart",
	"Use this when a pairing code has leaked. Every device, also yours, must pair again. The bridge restarts. Replace the Cloudflare service token at Cloudflare too; it is in the same code.": "Gebruik dit als een koppelcode is uitgelekt. Elk toestel, ook dat van jou, moet opnieuw koppelen. De bridge herstart. Vervang ook het servicetoken bij Cloudflare; dat zit in dezelfde code.",

	"The two passwords differ.":                                                                 "De twee wachtwoorden verschillen.",
	"The admin password is wrong.":                                                              "Het beheerwachtwoord klopt niet.",
	"Too many attempts. Wait a while and try again.":                                            "Te veel pogingen. Wacht even en probeer het opnieuw.",
	"Choose a password of at least 12 characters that differs from the name.":                   "Kies een wachtwoord van minstens 12 tekens dat verschilt van de naam.",
	"This name already exists.":                                                                 "Deze naam bestaat al.",
	"This no longer exists.":                                                                    "Dit bestaat niet meer.",
	"That did not work. See the log of the bridge.":                                             "Dat is niet gelukt. Zie het logboek van de bridge.",
	"The device list could not be read.":                                                        "De lijst met toestellen kon niet worden gelezen.",
	"A name has 3 to 32 characters: a-z, 0-9, dot, dash or underscore.":                         "Een naam heeft 3 tot 32 tekens: a-z, 0-9, punt, streepje of liggend streepje.",
	"Give the address as https://name, or http:// for an address on your home network.":         "Geef het adres als https://naam, of http:// voor een adres op je thuisnetwerk.",
	"Fill in both parts of the Cloudflare service token, or neither.":                           "Vul beide delen van het Cloudflare-servicetoken in, of geen van beide.",
	"Save the address of the bridge first.":                                                     "Bewaar eerst het adres van de bridge.",
	"The token comes from BRIDGE_TOKEN and cannot be replaced here.":                            "Het token komt uit BRIDGE_TOKEN en kan hier niet worden vervangen.",
	"Replacing the token failed. It may have changed already; check after the next restart.":    "Het token vervangen is mislukt. Het kan al wel gewijzigd zijn; controleer dat na de volgende herstart.",
	"The account was added.":                                                                    "Het account is toegevoegd.",
	"The password was changed.":                                                                 "Het wachtwoord is gewijzigd.",
	"The device was revoked.":                                                                   "Het toestel is ingetrokken.",
	"The pairing details were saved.":                                                           "De koppelgegevens zijn bewaard.",
	"Saved. Restart the bridge to apply it.":                                                    "Bewaard. Herstart de bridge om het toe te passen.",
	"The bridge is restarting. Reload this page in a moment.":                                   "De bridge herstart. Ververs deze pagina zo.",
	"The bridge token was replaced and the bridge is restarting. Every device must pair again.": "Het bridge-token is vervangen en de bridge herstart. Elk toestel moet opnieuw koppelen.",
}

func translate(lang, key string) string {
	if lang == "nl" {
		if v, ok := dutch[key]; ok {
			return v
		}
	}
	return key
}
