import unittest
from probe_terminal_capabilities import classify

class CapabilitiesTest(unittest.TestCase):
 def test_absence_is_unknown_not_unsupported(self):
  result=classify(b'')
  self.assertEqual(result['privateModes']['1006']['response'],'no_response_unknown')
  self.assertFalse(result['privateModes']['1006']['cliAllowsRemoteChange'])
  self.assertIsNone(result['kitty']['reportedFlags'])
 def test_mutable_and_fixed_states(self):
  result=classify(b'\x1b[?1000;1$y\x1b[?1004;2$y\x1b[?1006;0$y\x1b[?2004;4$y\x1b[>4;2m\x1b[?7u')
  for mode in ('1000','1004'):self.assertTrue(result['privateModes'][mode]['cliAllowsRemoteChange'])
  for mode in ('1006','2004'):self.assertFalse(result['privateModes'][mode]['cliAllowsRemoteChange'])
  self.assertEqual(result['modifyOtherKeys']['baseline'],2)
  self.assertEqual(result['kitty']['reportedFlags'],7)
  self.assertFalse(result['kitty']['positiveKeyboardInputTested'])
 def test_unrelated_input_is_not_reported(self):
  result=classify(b'synthetic-private-input\x1b[?9999;1$y')
  self.assertNotIn('synthetic',str(result));self.assertNotIn('9999',result['privateModes'])

if __name__=='__main__':unittest.main()
